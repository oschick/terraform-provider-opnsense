package routing

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/routing"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// gatewayResourceModel describes the resource data model. The current_*
// fields of core are virtual and not mapped.
type gatewayResourceModel struct {
	Name                      types.String `tfsdk:"name"`
	Description               types.String `tfsdk:"description"`
	Disabled                  types.Bool   `tfsdk:"disabled"`
	Interface                 types.String `tfsdk:"interface"`
	IPProtocol                types.String `tfsdk:"ipprotocol"`
	Gateway                   types.String `tfsdk:"gateway"`
	DefaultGW                 types.Bool   `tfsdk:"defaultgw"`
	FarGW                     types.Bool   `tfsdk:"fargw"`
	MonitorDisable            types.Bool   `tfsdk:"monitor_disable"`
	MonitorNoRoute            types.Bool   `tfsdk:"monitor_noroute"`
	MonitorKillStates         types.Bool   `tfsdk:"monitor_killstates"`
	MonitorKillStatesPriority types.Bool   `tfsdk:"monitor_killstates_priority"`
	Monitor                   types.String `tfsdk:"monitor"`
	ForceDown                 types.Bool   `tfsdk:"force_down"`
	NoSync                    types.Bool   `tfsdk:"nosync"`
	Priority                  types.Int64  `tfsdk:"priority"`
	Weight                    types.Int64  `tfsdk:"weight"`
	LatencyLow                types.Int64  `tfsdk:"latencylow"`
	LatencyHigh               types.Int64  `tfsdk:"latencyhigh"`
	LossLow                   types.Int64  `tfsdk:"losslow"`
	LossHigh                  types.Int64  `tfsdk:"losshigh"`
	Interval                  types.Int64  `tfsdk:"interval"`
	TimePeriod                types.Int64  `tfsdk:"time_period"`
	LossInterval              types.Int64  `tfsdk:"loss_interval"`
	DataLength                types.Int64  `tfsdk:"data_length"`

	Id types.String `tfsdk:"id"`
}

func gatewayResourceSchema() schema.Schema {
	// Optional and Computed: unset keeps the live value; a new gateway gets
	// the zero value ("" or false), not core's default, because the library
	// sends every key.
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
	optBool := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{
			MarkdownDescription: description + " Unset keeps the live value; a new gateway gets `false`.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.Bool{
				boolplanmodifier.UseStateForUnknown(),
			},
		}
	}
	optInt := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{
			MarkdownDescription: description + " Unset keeps the live value; a new gateway leaves it empty and core applies its probe default.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown(),
			},
		}
	}

	return schema.Schema{
		MarkdownDescription: "Routing gateways. Only stored gateways are managed: the built-in `Null4`/`Null6`, virtual and dynamic interface gateways have no UUID and can't be imported. " +
			"Import takes the UUID of a stored gateway (the `uuid` of `searchGateway` entries; an entry whose `uuid` equals its name is not stored). " +
			"A gateway can't be renamed in place (core refuses), so changing `name` replaces it, and a gateway that an interface, gateway group or static route uses can't be deleted.\n\n" +
			"~> **Interface assignment.** `interface` takes the logical identifier, e.g. `wan` or `opt3`. To look it up by description, " +
			"filter the `opnsense_interfaces_overview_all` data source: " +
			"`one([for i in data.opnsense_interfaces_overview_all.all.interfaces : i.identifier if i.description == \"IOT\"])`. " +
			"Core accepts only enabled, non-virtual interfaces, and refuses a dynamic gateway (empty `gateway`) on an interface with a static address of the same IP protocol.\n\n" +
			"Known limitation: when OPNsense saves a change but the service reconfigure then fails, the apply reports the error and the next plan shows no change, so the reconfigure is not retried; run it from the OPNsense GUI or change the object again.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Gateway name: 1 to 32 characters of `a-zA-Z0-9_-`. Changing it replaces the gateway.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"description": optString("Description for your reference."),
			"disabled":    optBool("Disable this gateway."),
			"interface": schema.StringAttribute{
				MarkdownDescription: "Logical identifier of the interface, e.g. `wan` or `opt3`. See the note on interface assignment.",
				Required:            true,
			},
			"ipprotocol": schema.StringAttribute{
				MarkdownDescription: "IP protocol: `inet` (IPv4) or `inet6` (IPv6).",
				Required:            true,
			},
			"gateway":                     optString("Gateway IP address. An empty value makes the gateway dynamic (taken from the interface)."),
			"defaultgw":                   optBool("Mark as the upstream (default) gateway."),
			"fargw":                       optBool("Allow a gateway address outside the interface subnet."),
			"monitor_disable":             optBool("Disable gateway monitoring. Core's own default is `true`."),
			"monitor_noroute":             optBool("Do not add a host route for the monitor address."),
			"monitor_killstates":          optBool("Kill states when the gateway goes down."),
			"monitor_killstates_priority": optBool("Kill states of lower-priority gateways when this one comes back."),
			"monitor":                     optString("Monitor IP address; empty monitors the gateway address."),
			"force_down":                  optBool("Treat the gateway as down."),
			"nosync":                      optBool("Do not synchronise this gateway to the HA peer."),
			"priority": schema.Int64Attribute{
				MarkdownDescription: "Priority, 0 to 255; lower wins. Core's default is 255.",
				Required:            true,
			},
			"weight": schema.Int64Attribute{
				MarkdownDescription: "Weight in a gateway group, 1 to 10. Core's default is 1.",
				Required:            true,
			},
			"latencylow":    optInt("Latency in ms above which the gateway is flagged as degraded; minimum 1."),
			"latencyhigh":   optInt("Latency in ms above which the gateway is considered down; minimum 1."),
			"losslow":       optInt("Packet loss in percent above which the gateway is flagged as degraded; 1 to 99."),
			"losshigh":      optInt("Packet loss in percent above which the gateway is considered down; 1 to 100."),
			"interval":      optInt("Probe interval in seconds; minimum 1."),
			"time_period":   optInt("Averaging period in seconds; minimum 1, and at least 2 times the sum of `interval` and `loss_interval` when all three are set."),
			"loss_interval": optInt("Time in seconds before a probe counts as lost; minimum 1."),
			"data_length":   optInt("Payload size of the probe in bytes; minimum 0."),
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the gateway.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// timePeriodTooShort reports a configuration where all three values are known
// and time_period is below 2*(interval+loss_interval). Core applies its
// defaults when a value is unset, so unset values are not judged.
func timePeriodTooShort(timePeriod, interval, lossInterval types.Int64) bool {
	for _, v := range []types.Int64{timePeriod, interval, lossInterval} {
		if v.IsNull() || v.IsUnknown() {
			return false
		}
	}
	return timePeriod.ValueInt64() < 2*(interval.ValueInt64()+lossInterval.ValueInt64())
}

// optInt64ToString sends an unset (null or unknown) value as empty, which core
// accepts for the optional probe settings.
func optInt64ToString(v types.Int64) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return tools.Int64ToString(v.ValueInt64())
}

func convertGatewaySchemaToStruct(d *gatewayResourceModel) *routing.Gateway {
	return &routing.Gateway{
		Disabled:                  tools.BoolToString(d.Disabled.ValueBool()),
		Name:                      d.Name.ValueString(),
		Description:               d.Description.ValueString(),
		Interface:                 api.SelectedMap(d.Interface.ValueString()),
		IPProtocol:                api.SelectedMap(d.IPProtocol.ValueString()),
		Gateway:                   d.Gateway.ValueString(),
		DefaultGW:                 tools.BoolToString(d.DefaultGW.ValueBool()),
		FarGW:                     tools.BoolToString(d.FarGW.ValueBool()),
		MonitorDisable:            tools.BoolToString(d.MonitorDisable.ValueBool()),
		MonitorNoRoute:            tools.BoolToString(d.MonitorNoRoute.ValueBool()),
		MonitorKillStates:         tools.BoolToString(d.MonitorKillStates.ValueBool()),
		MonitorKillStatesPriority: tools.BoolToString(d.MonitorKillStatesPriority.ValueBool()),
		Monitor:                   d.Monitor.ValueString(),
		ForceDown:                 tools.BoolToString(d.ForceDown.ValueBool()),
		NoSync:                    tools.BoolToString(d.NoSync.ValueBool()),
		Priority:                  tools.Int64ToString(d.Priority.ValueInt64()),
		Weight:                    tools.Int64ToString(d.Weight.ValueInt64()),
		LatencyLow:                optInt64ToString(d.LatencyLow),
		LatencyHigh:               optInt64ToString(d.LatencyHigh),
		LossLow:                   optInt64ToString(d.LossLow),
		LossHigh:                  optInt64ToString(d.LossHigh),
		Interval:                  optInt64ToString(d.Interval),
		TimePeriod:                optInt64ToString(d.TimePeriod),
		LossInterval:              optInt64ToString(d.LossInterval),
		DataLength:                optInt64ToString(d.DataLength),
	}
}

func convertGatewayStructToSchema(d *routing.Gateway) *gatewayResourceModel {
	return &gatewayResourceModel{
		Disabled:                  types.BoolValue(tools.StringToBool(d.Disabled)),
		Name:                      types.StringValue(d.Name),
		Description:               types.StringValue(d.Description),
		Interface:                 types.StringValue(d.Interface.String()),
		IPProtocol:                types.StringValue(d.IPProtocol.String()),
		Gateway:                   types.StringValue(d.Gateway),
		DefaultGW:                 types.BoolValue(tools.StringToBool(d.DefaultGW)),
		FarGW:                     types.BoolValue(tools.StringToBool(d.FarGW)),
		MonitorDisable:            types.BoolValue(tools.StringToBool(d.MonitorDisable)),
		MonitorNoRoute:            types.BoolValue(tools.StringToBool(d.MonitorNoRoute)),
		MonitorKillStates:         types.BoolValue(tools.StringToBool(d.MonitorKillStates)),
		MonitorKillStatesPriority: types.BoolValue(tools.StringToBool(d.MonitorKillStatesPriority)),
		Monitor:                   types.StringValue(d.Monitor),
		ForceDown:                 types.BoolValue(tools.StringToBool(d.ForceDown)),
		NoSync:                    types.BoolValue(tools.StringToBool(d.NoSync)),
		Priority:                  types.Int64Value(tools.StringToInt64(d.Priority)),
		Weight:                    types.Int64Value(tools.StringToInt64(d.Weight)),
		LatencyLow:                tools.StringToInt64Null(d.LatencyLow),
		LatencyHigh:               tools.StringToInt64Null(d.LatencyHigh),
		LossLow:                   tools.StringToInt64Null(d.LossLow),
		LossHigh:                  tools.StringToInt64Null(d.LossHigh),
		Interval:                  tools.StringToInt64Null(d.Interval),
		TimePeriod:                tools.StringToInt64Null(d.TimePeriod),
		LossInterval:              tools.StringToInt64Null(d.LossInterval),
		DataLength:                tools.StringToInt64Null(d.DataLength),
	}
}
