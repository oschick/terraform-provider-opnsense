package monit

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/monit"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// serviceResourceModel describes the resource data model.
type serviceResourceModel struct {
	Enabled      types.Bool   `tfsdk:"enabled"`
	Name         types.String `tfsdk:"name"`
	Description  types.String `tfsdk:"description"`
	Type         types.String `tfsdk:"type"`
	Pidfile      types.String `tfsdk:"pidfile"`
	Match        types.String `tfsdk:"match"`
	Path         types.String `tfsdk:"path"`
	Timeout      types.Int64  `tfsdk:"timeout"`
	Starttimeout types.Int64  `tfsdk:"start_timeout"`
	Address      types.String `tfsdk:"address"`
	Interface    types.String `tfsdk:"interface"`
	Start        types.String `tfsdk:"start"`
	Stop         types.String `tfsdk:"stop"`
	Tests        types.Set    `tfsdk:"tests"`
	Depends      types.Set    `tfsdk:"depends"`
	Polltime     types.String `tfsdk:"polltime"`

	Id types.String `tfsdk:"id"`
}

func serviceResourceSchema() schema.Schema {
	optString := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description + " Unset keeps the live value.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		}
	}
	optSet := func(description string) schema.SetAttribute {
		return schema.SetAttribute{
			ElementType:         types.StringType,
			MarkdownDescription: description + " An empty set references none. Unset keeps the live value.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.Set{
				setplanmodifier.UseStateForUnknown(),
			},
		}
	}

	return schema.Schema{
		MarkdownDescription: "A monit service check. The system defaults `$HOST` and `RootFs` belong to OPNsense and are not managed here; importing them is refused. Known limitation: when OPNsense saves a change but the service reconfigure then fails, the apply reports the error and the next plan shows no change, so the reconfigure is not retried; run it from the OPNsense GUI or change the object again.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable this service.",
				Required:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Unique name of the service, up to 255 of letters, digits and `._-$`.",
				Required:            true,
			},
			"description": optString("Description for your reference."),
			"type": schema.StringAttribute{
				MarkdownDescription: "Service type: `process`, `file`, `fifo`, `filesystem`, `directory`, `host`, `system`, `custom` or `network`.",
				Required:            true,
			},
			"pidfile": optString("Absolute path of the PID file, for the `process` type."),
			"match":   optString("Pattern matching the process command line, for the `process` type."),
			"path":    optString("Absolute path of the file, fifo, filesystem or directory, for the matching types."),
			"timeout": schema.Int64Attribute{
				MarkdownDescription: "Seconds a test may fail before its action runs, 1 to 86400.",
				Required:            true,
			},
			"start_timeout": schema.Int64Attribute{
				MarkdownDescription: "Seconds to wait for the start program, 0 to 86400.",
				Required:            true,
			},
			"address":   optString("Host address, for the `host` and `network` types."),
			"interface": optString("Network interface, for the `network` type."),
			"start":     optString("Program and arguments that start the service, beginning with an absolute path."),
			"stop":      optString("Program and arguments that stop the service, beginning with an absolute path."),
			"tests":     optSet("UUIDs of the `opnsense_monit_test` resources to run, so a configuration can reference `opnsense_monit_test.x.id`."),
			"depends":   optSet("UUIDs of the `opnsense_monit_service` resources this service depends on."),
			"polltime":  optString("Cron-like polling time, overriding the global interval."),
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the service.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func convertServiceSchemaToStruct(d *serviceResourceModel) *monit.Service {
	return &monit.Service{
		Enabled:      tools.BoolToString(d.Enabled.ValueBool()),
		Name:         d.Name.ValueString(),
		Description:  d.Description.ValueString(),
		Type:         api.SelectedMap(d.Type.ValueString()),
		Pidfile:      d.Pidfile.ValueString(),
		Match:        d.Match.ValueString(),
		Path:         d.Path.ValueString(),
		Timeout:      tools.Int64ToString(d.Timeout.ValueInt64()),
		Starttimeout: tools.Int64ToString(d.Starttimeout.ValueInt64()),
		Address:      d.Address.ValueString(),
		Interface:    api.SelectedMap(d.Interface.ValueString()),
		Start:        d.Start.ValueString(),
		Stop:         d.Stop.ValueString(),
		Tests:        api.SelectedMapList(tools.SetToStringSlice(d.Tests)),
		Depends:      api.SelectedMapList(tools.SetToStringSlice(d.Depends)),
		Polltime:     d.Polltime.ValueString(),
	}
}

func convertServiceStructToSchema(d *monit.Service) *serviceResourceModel {
	return &serviceResourceModel{
		Enabled:      types.BoolValue(tools.StringToBool(d.Enabled)),
		Name:         types.StringValue(d.Name),
		Description:  types.StringValue(d.Description),
		Type:         types.StringValue(d.Type.String()),
		Pidfile:      types.StringValue(d.Pidfile),
		Match:        types.StringValue(d.Match),
		Path:         types.StringValue(d.Path),
		Timeout:      types.Int64Value(tools.StringToInt64(d.Timeout)),
		Starttimeout: types.Int64Value(tools.StringToInt64(d.Starttimeout)),
		Address:      types.StringValue(d.Address),
		Interface:    types.StringValue(d.Interface.String()),
		Start:        types.StringValue(d.Start),
		Stop:         types.StringValue(d.Stop),
		Tests:        tools.StringSliceToSet(d.Tests),
		Depends:      tools.StringSliceToSet(d.Depends),
		Polltime:     types.StringValue(d.Polltime),
	}
}
