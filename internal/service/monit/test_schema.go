package monit

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/monit"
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
		MarkdownDescription: "A monit test: a condition and the action monit takes when it holds. Services reference tests by their `id`.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the test, up to 255 of letters, digits, spaces and `._-`.",
				Required:            true,
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Test type, e.g. `Custom`, `Existence`, `SystemResource`, `ProcessResource`, `NetworkPing`, `SpaceUsage`.",
				Required:            true,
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

func convertTestSchemaToStruct(d *testResourceModel) *monit.Test {
	return &monit.Test{
		Name:      d.Name.ValueString(),
		Type:      api.SelectedMap(d.Type.ValueString()),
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
