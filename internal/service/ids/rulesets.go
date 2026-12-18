package ids

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/ids"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &rulesetsResource{}
var _ resource.ResourceWithConfigure = &rulesetsResource{}
var _ resource.ResourceWithImportState = &rulesetsResource{}

// rulesetsID is the id of the one rulesets object a firewall has.
const rulesetsID = "ids_rulesets"

// filenamePattern is the files.file.filename mask of core's IDS.xml without whitespace, commas and slashes.
var filenamePattern = regexp.MustCompile(`^[0-9A-Za-z._-]+$`)

type rulesetsResource struct {
	client opnsense.Client
}

func newRulesetsResource() resource.Resource {
	return &rulesetsResource{}
}

type rulesetsResourceModel struct {
	Enabled types.Set    `tfsdk:"enabled"`
	Id      types.String `tfsdk:"id"`
}

func (r *rulesetsResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ids_rulesets"
}

func (r *rulesetsResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = rulesetsResourceSchema()
}

func rulesetsResourceSchema() schema.Schema {
	return schema.Schema{
		Version: 1,
		MarkdownDescription: "The enabled intrusion detection rulesets of OPNsense core, as one authoritative set. Declare it once per firewall. Import takes any ID.\n\n" +
			"Create and update enable the listed rulesets, disable every other enabled ruleset, then download the rules (`ids/service/updateRules`) and wait for it. " +
			"A listed ruleset without a downloaded file afterwards (core's downloader only logs a failed download) or a failed update is a warning: the toggles stay saved, read leaves out every ruleset without a file and the next plan retries the download. " +
			"Delete disables the listed rulesets and runs the same update, which removes their files.\n\n" +
			"~> **The download needs the internet.** The firewall fetches the rules from their publisher (for ET Open, rules.emergingthreats.net) and the update blocks until it is done.\n\n" +
			"-> Policies (`opnsense_ids_policy`) match only the downloaded rules; make them depend on this resource.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.SetAttribute{
				MarkdownDescription: "Filenames of the enabled rulesets, as `ids/settings/listRulesets` names them (for example `emerging-scan.rules`). Every other ruleset is disabled.",
				ElementType:         types.StringType,
				Required:            true,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.RegexMatches(filenamePattern, "must be a ruleset filename")),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Always `" + rulesetsID + "`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *rulesetsResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, resp)
}

// enabledOf returns the sorted filenames enabled in list; withFile keeps only those with a downloaded file.
func enabledOf(list map[string]ids.Ruleset, withFile bool) []string {
	var out []string
	for name, rs := range list {
		if rs.Enabled == "1" && (!withFile || rs.ModifiedLocal != "") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// apply makes want the enabled set and downloads the rules. toggled reports whether it got past the checks that
// change nothing; downloadErr is a failed or partial download after the toggles were saved.
func (r *rulesetsResource) apply(ctx context.Context, want []string) (toggled bool, downloadErr, err error) {
	c := r.client.Ids()
	list, err := c.ListRulesets(ctx)
	if err != nil {
		return false, nil, err
	}
	wanted := map[string]bool{}
	var unknown, enable, disable []string
	for _, name := range want {
		wanted[name] = true
		rs, ok := list[name]
		switch {
		case !ok:
			unknown = append(unknown, name)
		case rs.Enabled != "1":
			enable = append(enable, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return false, nil, fmt.Errorf("not installable rulesets: %s", strings.Join(unknown, ", "))
	}
	for _, name := range enabledOf(list, false) {
		if !wanted[name] {
			disable = append(disable, name)
		}
	}
	sort.Strings(enable)
	if err := c.ToggleRulesets(ctx, enable, true); err != nil {
		return true, nil, err
	}
	if err := c.ToggleRulesets(ctx, disable, false); err != nil {
		return true, nil, err
	}
	if err := c.UpdateRules(ctx); err != nil {
		return true, err, nil
	}

	after, err := c.ListRulesets(ctx)
	if err != nil {
		return true, nil, err
	}
	var missing []string
	for _, name := range want {
		if after[name].ModifiedLocal == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return true, fmt.Errorf("the rule download left no file for: %s; check the firewall's system log for the download error", strings.Join(missing, ", ")), nil
	}
	return true, nil, nil
}

// write saves the plan once the toggles ran. A failed download is a warning, not an error: an error would taint a
// new resource, and its replacement would disable the set and delete the files that did download. Read leaves out
// the rulesets without a file, so the next plan retries the download.
func (r *rulesetsResource) write(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var data rulesetsResourceModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}
	data.Id = types.StringValue(rulesetsID)
	toggled, downloadErr, err := r.apply(ctx, tools.SetToStringSlice(data.Enabled))
	if toggled {
		diags.Append(state.Set(ctx, &data)...)
	}
	if downloadErr != nil {
		diags.AddWarning("IDS rule download incomplete",
			fmt.Sprintf("The rulesets are enabled but the download did not complete: %s. The next plan retries it.", downloadErr))
	}
	if err != nil {
		diags.AddError("Client Error", fmt.Sprintf("Unable to apply IDS rulesets, got error: %s", err))
	}
}

func (r *rulesetsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *rulesetsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *rulesetsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	list, err := r.client.Ids().ListRulesets(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read IDS rulesets, got error: %s", err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &rulesetsResourceModel{
		Enabled: tools.StringSliceToSet(enabledOf(list, true)), // a ruleset without a file is not in effect
		Id:      types.StringValue(rulesetsID),
	})...)
}

// Delete disables the rulesets of the state that are still enabled and runs the update, which removes their files.
func (r *rulesetsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data rulesetsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c := r.client.Ids()
	err := func() error {
		list, err := c.ListRulesets(ctx)
		if err != nil {
			return err
		}
		var disable []string
		for _, name := range tools.SetToStringSlice(data.Enabled) {
			if list[name].Enabled == "1" {
				disable = append(disable, name)
			}
		}
		sort.Strings(disable)
		if err := c.ToggleRulesets(ctx, disable, false); err != nil {
			return err
		}
		return c.UpdateRules(ctx)
	}()
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to disable IDS rulesets, got error: %s", err))
	}
}

// ImportState accepts any ID; Read fills the enabled set.
func (r *rulesetsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), rulesetsID)...)
}

// configureClient returns the client of a configured provider, nil before configuration.
func configureClient(req resource.ConfigureRequest, resp *resource.ConfigureResponse) opnsense.Client {
	if req.ProviderData == nil {
		return nil
	}
	apiClient, ok := req.ProviderData.(*api.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *api.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData))
		return nil
	}
	return opnsense.NewClient(apiClient)
}
