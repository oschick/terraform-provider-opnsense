package monit

import (
	"context"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/monit"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// testResourceModel describes the resource data model.
type testResourceModel struct {
	Name      types.String `tfsdk:"name"`
	Type      types.String `tfsdk:"type"`
	Condition types.String `tfsdk:"condition"`
	Action    types.String `tfsdk:"action"`
	Path      types.String `tfsdk:"path"`

	Id types.String `tfsdk:"id"`
}

func testResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "A monit test: a condition and the action monit takes when it holds. Services reference tests by their `id`. Known limitation: when OPNsense saves a change but the service reconfigure then fails, the apply reports the error and the next plan shows no change, so the reconfigure is not retried; run it from the OPNsense GUI or change the object again.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the test, up to 255 of letters, digits, spaces and `._-`.",
				Required:            true,
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Test type. OPNsense derives it from `condition` on every create and condition change, so it cannot be set.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					typeFollowsCondition{},
				},
			},
			"condition": schema.StringAttribute{
				MarkdownDescription: "The monit condition, e.g. `failed ping`.",
				Required:            true,
			},
			"action": schema.StringAttribute{
				MarkdownDescription: "Action when the condition holds: `alert`, `restart`, `start`, `stop`, `exec` or `unmonitor`.",
				Required:            true,
			},
			"path": schema.StringAttribute{
				MarkdownDescription: "Absolute path of the program for the `exec` action. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the test.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// typeFollowsCondition keeps the stored type while the condition is unchanged
// and plans it unknown on create and whenever the condition changes, because
// OPNsense derives the type from the condition.
type typeFollowsCondition struct{}

func (typeFollowsCondition) Description(context.Context) string {
	return "Keeps the type unless the condition changes."
}

func (m typeFollowsCondition) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (typeFollowsCondition) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() {
		return
	}
	var planned, stored types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("condition"), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("condition"), &stored)...)
	if resp.Diagnostics.HasError() || !planned.Equal(stored) {
		return
	}
	resp.PlanValue = req.StateValue
}

// sentType is the type sent with a write. OPNsense overrides it from the
// condition, so only a value that cannot trip its link-to-service guard is
// sent: the stored type on update, `Custom` on create.
func sentType(t types.String) string {
	if t.IsNull() || t.IsUnknown() || t.ValueString() == "" {
		return "Custom"
	}
	return t.ValueString()
}

func convertTestSchemaToStruct(d *testResourceModel) *monit.Test {
	return &monit.Test{
		Name:      d.Name.ValueString(),
		Type:      api.SelectedMap(sentType(d.Type)),
		Condition: d.Condition.ValueString(),
		Action:    api.SelectedMap(d.Action.ValueString()),
		Path:      d.Path.ValueString(),
	}
}

func convertTestStructToSchema(d *monit.Test) *testResourceModel {
	return &testResourceModel{
		Name:      types.StringValue(d.Name),
		Type:      types.StringValue(d.Type.String()),
		Condition: types.StringValue(d.Condition),
		Action:    types.StringValue(d.Action.String()),
		Path:      types.StringValue(d.Path),
	}
}
