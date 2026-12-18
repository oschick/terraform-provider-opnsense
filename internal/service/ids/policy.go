package ids

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/ids"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &policyResource{}
var _ resource.ResourceWithConfigure = &policyResource{}
var _ resource.ResourceWithImportState = &policyResource{}

// classtypeKey prefixes a classtype in core's policy content (PolicyContentField: "<property>.<value>").
const classtypeKey = "classtype."

// classtypePattern is a classtype name of classification.config; it has no "." so read-back markers never match it.
var classtypePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Option values of core's IDS.xml (stable/26.7, identical on master), policies.policy.new_action, lines 66-75.
var newActionValues = []string{"default", "alert", "drop", "disable"}

type policyResource struct {
	client opnsense.Client
}

func newPolicyResource() resource.Resource {
	return &policyResource{}
}

// policyResourceModel maps enabled, prio, the classtype part of content, new_action and description. The action
// filter and rulesets are always written empty: the policy matches every enabled ruleset whatever a rule's action.
type policyResourceModel struct {
	Enabled     types.Bool   `tfsdk:"enabled"`
	Prio        types.Int64  `tfsdk:"prio"`
	Classtype   types.Set    `tfsdk:"classtype"`
	NewAction   types.String `tfsdk:"new_action"`
	Description types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

func (r *policyResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ids_policy"
}

func (r *policyResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = policyResourceSchema()
}

func policyResourceSchema() schema.Schema {
	return schema.Schema{
		Version: 1,
		MarkdownDescription: "An intrusion detection policy of OPNsense core: it sets the action of every rule it matches in the enabled rulesets. Import takes the UUID of the policy.\n\n" +
			"Policies are evaluated in order of `prio`, lowest first; the first match decides. A rule no policy matches keeps its shipped action and state.\n\n" +
			"Equal priorities run in UUID order, so give every policy its own `prio`.\n\n" +
			"~> **The classtypes must exist in the downloaded rules.** Core offers as content only the metadata of the enabled, downloaded rules: a classtype no such rule carries fails validation (`Policy rule not found.`) and drops out of the policy when it is read. Depend on `opnsense_ids_rulesets` and check its download.\n\n" +
			"~> **Every write restarts Suricata.** Each create, update and delete runs `ids/service/reconfigure`, which installs the rules with the policies and restarts Suricata while intrusion detection is enabled: a short detection gap, and on an inline (IPS) install a traffic interruption. " +
			"When the save succeeds and the reconfigure fails, the policy stays saved but is not applied until the next rule install (`ids update`, daily by cron).\n\n" +
			"-> **Only the classtype filter is managed.** The `action` filter and `rulesets` are always written empty, so the policy matches every enabled ruleset whatever a rule's current action. " +
			"Filters set outside Terraform (an action filter, rulesets, another content property) read back as `classtype` entries named `<field>.<value>` while core still lists them as options, so the next plan removes them; content values no downloaded rule carries do not read back at all.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the policy back and fails when OPNsense returned different values. Only the field names are reported.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether the policy is enabled. Defaults to `true`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true), // XML line 31
			},
			"prio": schema.Int64Attribute{
				MarkdownDescription: "Priority, 0 or higher; the lowest matching priority wins, equal priorities run in UUID order.",
				Required:            true,
				Validators:          []validator.Int64{int64validator.AtLeast(0)},
			},
			"classtype": schema.SetAttribute{
				MarkdownDescription: "Classtypes the policy matches (for example `trojan-activity`); a rule matches when its classtype is in the set. An explicit `[]` matches every rule.",
				ElementType:         types.StringType,
				Required:            true,
				Validators: []validator.Set{setvalidator.ValueStringsAre(
					stringvalidator.RegexMatches(classtypePattern, "must be a classtype name: letters, digits, '-' and '_'"),
				)},
			},
			"new_action": schema.StringAttribute{
				MarkdownDescription: "Action for the matched rules: `alert` and `drop` enable the rule with that action, `disable` disables it, `default` keeps the shipped state. `drop` only alerts in IDS (pcap) mode but drops traffic on an IPS (netmap) install. Defaults to `alert`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("alert"), // XML line 68
				Validators:          []validator.String{stringvalidator.OneOf(newActionValues...)},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description; it names the policy in the rule list's `matched_policy`.",
				Required:            true,
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the policy.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func convertPolicySchemaToStruct(d *policyResourceModel) *ids.Policy {
	content := api.SelectedMapList{}
	for _, c := range tools.SetToStringSlice(d.Classtype) {
		content = append(content, classtypeKey+c)
	}
	return &ids.Policy{
		Enabled:     tools.BoolToString(d.Enabled.ValueBool()),
		Prio:        tools.Int64ToString(d.Prio.ValueInt64()),
		Action:      api.SelectedMapList{},
		Rulesets:    api.SelectedMapList{},
		Content:     content,
		NewAction:   api.SelectedMap(d.NewAction.ValueString()),
		Description: d.Description.ValueString(),
	}
}

// convertPolicyStructToSchema keeps every filter it does not manage visible as a "<field>.<value>" entry in
// classtype, which the classtype validator never accepts from configuration.
func convertPolicyStructToSchema(d *ids.Policy, id string) *policyResourceModel {
	var classtypes []string
	for _, c := range d.Content {
		if name, ok := strings.CutPrefix(c, classtypeKey); ok && classtypePattern.MatchString(name) {
			classtypes = append(classtypes, name)
		} else {
			classtypes = append(classtypes, c)
		}
	}
	for _, a := range d.Action {
		classtypes = append(classtypes, "action."+a)
	}
	for _, rs := range d.Rulesets {
		classtypes = append(classtypes, "rulesets."+rs)
	}
	return &policyResourceModel{
		Enabled:     types.BoolValue(tools.StringToBool(d.Enabled)),
		Prio:        types.Int64Value(tools.StringToInt64(d.Prio)),
		Classtype:   tools.StringSliceToSet(classtypes),
		NewAction:   types.StringValue(d.NewAction.String()),
		Description: types.StringValue(d.Description),
		Id:          types.StringValue(id),
	}
}

// contentHint explains core's content validation message.
func contentHint(err error) string {
	if strings.Contains(err.Error(), "Policy rule not found") {
		return "; every classtype must occur in the enabled, downloaded rules: check the opnsense_ids_rulesets download"
	}
	return ""
}

func (r *policyResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, resp)
}

// readBack fetches the live policy after a write and checks it against what was sent. Only the names of the
// differing fields are reported, never values.
func (r *policyResource) readBack(ctx context.Context, id string, sent *ids.Policy) (*policyResourceModel, error) {
	live, err := r.client.Ids().GetPolicy(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertPolicyStructToSchema(live, id)
	if sent != nil {
		if diff := differingFields(sent, live); len(diff) > 0 {
			return model, fmt.Errorf("OPNsense saved the policy but returned different values for: %s; the write did not take effect", strings.Join(diff, ", "))
		}
	}
	return model, nil
}

// differingFields returns the JSON keys whose wire form differs between a and b, sorted.
func differingFields(a, b any) []string {
	toMap := func(v any) map[string]any {
		raw, _ := json.Marshal(v)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return out
	}
	am, bm := toMap(a), toMap(b)
	var diff []string
	for k, v := range am {
		if !reflect.DeepEqual(v, bm[k]) {
			diff = append(diff, k)
		}
	}
	sort.Strings(diff)
	return diff
}

func (r *policyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data policyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent := convertPolicySchemaToStruct(&data)
	id, err := r.client.Ids().AddPolicy(ctx, sent)

	// A stored policy stays tracked even when the reconfigure or the read-back fails.
	if id != "" {
		state, readErr := r.readBack(ctx, id, sent)
		if state == nil {
			state = convertPolicyStructToSchema(sent, id)
		}
		if err == nil {
			err = readErr
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create IDS policy, got error: %s%s", err, contentHint(err)))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *policyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data policyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString(), nil)
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "IDS policy not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read IDS policy, got error: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *policyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data policyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := data.Id.ValueString()

	sent := convertPolicySchemaToStruct(&data)
	if err := r.client.Ids().UpdatePolicy(ctx, id, sent); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update IDS policy, got error: %s%s", err, contentHint(err)))
		return
	}

	model, err := r.readBack(ctx, id, sent)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to verify IDS policy after update, got error: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *policyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data policyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.Ids().DeletePolicy(ctx, data.Id.ValueString()); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete IDS policy, got error: %s", err))
	}
}

// ImportState takes the UUID of a stored policy and makes no API call.
func (r *policyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID", fmt.Sprintf("Expected the UUID of an IDS policy, got %q.", req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
