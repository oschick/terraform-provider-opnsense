package auth

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/auth"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &groupResource{}
var _ resource.ResourceWithConfigure = &groupResource{}
var _ resource.ResourceWithImportState = &groupResource{}

type groupResource struct {
	base
}

func newGroupResource() resource.Resource {
	return &groupResource{}
}

type groupResourceModel struct {
	Name           types.String `tfsdk:"name"`
	Description    types.String `tfsdk:"description"`
	Privileges     types.Set    `tfsdk:"privileges"`
	SourceNetworks types.Set    `tfsdk:"source_networks"`
	Gid            types.String `tfsdk:"gid"`

	Id types.String `tfsdk:"id"`
}

func (r *groupResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_auth_group"
}

func (r *groupResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = groupResourceSchema()
}

func emptySet() types.Set {
	return types.SetValueMust(types.StringType, []attr.Value{})
}

func groupResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Local groups of OPNsense (System: Access: Groups). Import takes the UUID of the group.\n\n" +
			"~> **Root-of-trust use only.** Group privileges decide what every member may do, including the users automation logs in with. " +
			"Use this resource only in a configuration applied by the operator whose state automation cannot read.\n\n" +
			"~> **Lockout guard.** Before every create, update, delete and import the provider reads the firewall and refuses the group when it has scope `system`, is `admins`, " +
			"or has a member listed in the provider's `protected_users`. The provider refuses every write while `protected_users` is not set or any of its names does not match exactly one live user.\n\n" +
			"~> **Import, then write every live value.** Unset attributes take their default, so applying a partial configuration after an import resets `description`, `privileges` and `source_networks` to empty. " +
			"Copy the live values into the configuration before the first apply.\n\n" +
			"~> **Members are not managed here.** Set membership on the user with `opnsense_auth_user.group_memberships`; this resource never posts the member list, so members added elsewhere stay.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the group back and fails when OPNsense returned different values. Only the field names are reported.",
		Version: 1,
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Group name: up to 32 letters, digits, `.`, `-` and `_`. Changing it replaces the group.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^[a-zA-Z0-9.\-_]{1,32}$`), "must be 1 to 32 letters, digits, '.', '-' or '_'"),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description for your reference. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"privileges": schema.SetAttribute{
				MarkdownDescription: "Privilege IDs granted to the members, such as `page-diagnostics-authentication`. Defaults to none.",
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				Default:             setdefault.StaticValue(emptySet()),
			},
			"source_networks": schema.SetAttribute{
				MarkdownDescription: "Networks, in lowercase CIDR notation, from which the group's privileges apply; with none they apply from any address. Defaults to none.",
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				Default:             setdefault.StaticValue(emptySet()),
			},
			"gid": schema.StringAttribute{
				MarkdownDescription: "Group ID, assigned by OPNsense. Use it in `opnsense_auth_user.group_memberships`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"id": idAttr("group"),
		},
	}
}

func convertGroupSchemaToStruct(d *groupResourceModel) *auth.Group {
	return &auth.Group{
		Name:           d.Name.ValueString(),
		Description:    d.Description.ValueString(),
		Privilege:      api.SelectedMapList(tools.SetToStringSlice(d.Privileges)),
		SourceNetworks: api.SelectedMapList(tools.SetToStringSlice(d.SourceNetworks)),
	}
}

func convertGroupStructToSchema(d *auth.Group, gid, id string) *groupResourceModel {
	return &groupResourceModel{
		Name:           types.StringValue(d.Name),
		Description:    types.StringValue(d.Description),
		Privileges:     setOf(d.Privilege),
		SourceNetworks: setOf(d.SourceNetworks),
		Gid:            types.StringValue(gid),
		Id:             types.StringValue(id),
	}
}

// setOf maps a list read from core to a set; an empty list becomes an empty
// set, matching the static default.
func setOf(list []string) types.Set {
	if s := tools.StringSliceToSet(list); len(s.Elements()) > 0 {
		return s
	}
	return emptySet()
}

func (r *groupResource) readBack(ctx context.Context, id string, sent *auth.Group) (*groupResourceModel, error) {
	live, err := r.client.Auth().GetGroup(ctx, id)
	if err != nil {
		return nil, err
	}
	ident, err := r.client.Auth().GetGroupIdentity(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertGroupStructToSchema(live, ident.GroupId, id)
	if sent != nil {
		if diff := differingFields(sent, live); len(diff) > 0 {
			return model, fmt.Errorf("OPNsense saved the group but returned different values for: %s; the write did not take effect", strings.Join(diff, ", "))
		}
	}
	return model, nil
}

func (r *groupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data groupResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	g, err := r.guard()
	if err == nil {
		err = g.checkGroup(ctx, "", data.Name.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to create group", err.Error())
		return
	}

	sent := convertGroupSchemaToStruct(&data)
	id, err := r.client.Auth().AddGroup(ctx, sent)
	// When the read-back fails, state takes what was sent so the created group stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id, sent)
		if state == nil {
			state = convertGroupStructToSchema(sent, "", id)
			state.Gid = types.StringNull()
		}
		if err == nil {
			err = readErr
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create group, got error: %s", err))
		return
	}
	tflog.Trace(ctx, "created a group")
}

func (r *groupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data groupResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString(), nil)
	if err != nil {
		var notFound *errs.NotFoundError
		if errors.As(err, &notFound) {
			tflog.Warn(ctx, "group not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read group, got error: %s", err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *groupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data groupResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := data.Id.ValueString()

	g, err := r.guard()
	if err == nil {
		err = g.checkGroup(ctx, id, data.Name.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to update group", err.Error())
		return
	}

	sent := convertGroupSchemaToStruct(&data)
	if err := r.client.Auth().UpdateGroup(ctx, id, sent); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update group, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, id, sent)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to verify group after update, got error: %s", err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *groupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}

	g, err := r.guard()
	if err == nil {
		err = g.checkGroup(ctx, id.ValueString(), "")
	}
	if errors.Is(err, errGone) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete group", err.Error())
		return
	}

	if err := r.client.Auth().DeleteGroup(ctx, id.ValueString()); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete group, got error: %s", err))
	}
}

// ImportState takes the UUID of a group that passes the lockout guard.
func (r *groupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	g, err := r.guard()
	if err != nil {
		resp.Diagnostics.AddError("Import refused", err.Error())
		return
	}
	importChecked(ctx, "group", req, resp, func(id string) error { return g.checkGroup(ctx, id, "") })
}
