package syslog

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/syslog"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// destinationResourceModel describes the resource data model.
type destinationResourceModel struct {
	Enabled     types.Bool   `tfsdk:"enabled"`
	Transport   types.String `tfsdk:"transport"`
	Level       types.Set    `tfsdk:"level"`
	Facility    types.Set    `tfsdk:"facility"`
	Program     types.Set    `tfsdk:"program"`
	Hostname    types.String `tfsdk:"hostname"`
	Certificate types.String `tfsdk:"certificate"`
	Port        types.Int64  `tfsdk:"port"`
	Rfc5424     types.Bool   `tfsdk:"rfc5424"`
	Suppress    types.Bool   `tfsdk:"suppress"`
	Description types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

func destinationResourceSchema() schema.Schema {
	setAttr := func(description string) schema.SetAttribute {
		return schema.SetAttribute{
			ElementType:         types.StringType,
			MarkdownDescription: description + " An empty set matches all. Unset keeps the live value.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.Set{
				setplanmodifier.UseStateForUnknown(),
			},
		}
	}

	return schema.Schema{
		MarkdownDescription: "Remote syslog destinations. Logs matching the selected levels, facilities and programs are forwarded to the destination. Known limitation: when OPNsense saves a change but the service reconfigure then fails, the apply reports the error and the next plan shows no change, so the reconfigure is not retried; run it from the OPNsense GUI or change the object again.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable this destination.",
				Required:            true,
			},
			"transport": schema.StringAttribute{
				MarkdownDescription: "Transport protocol: one of `udp4`, `tcp4`, `udp6`, `tcp6`, `tls4`, `tls6`.",
				Required:            true,
			},
			"level":    setAttr("Severities to forward, e.g. `info`, `warn`, `err`; the keys are `debug`, `info`, `notice`, `warn`, `err`, `crit`, `alert`, `emerg`."),
			"facility": setAttr("Facilities to forward, e.g. `kern`, `daemon`, `local0`."),
			"program":  setAttr("Programs (applications) to forward, e.g. `filterlog`."),
			"hostname": schema.StringAttribute{
				MarkdownDescription: "Hostname or IP address of the receiver.",
				Required:            true,
			},
			"certificate": schema.StringAttribute{
				MarkdownDescription: "UUID of the client certificate for TLS transports. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"port": schema.Int64Attribute{
				MarkdownDescription: "Port of the receiver.",
				Required:            true,
			},
			"rfc5424": schema.BoolAttribute{
				MarkdownDescription: "Use the RFC 5424 message format. Unset keeps the live value; a new destination gets `false`.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"suppress": schema.BoolAttribute{
				MarkdownDescription: "Suppress the matching messages from the local log. Unset keeps the live value; a new destination gets `false`.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description for your reference. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the destination.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func convertDestinationSchemaToStruct(d *destinationResourceModel) *syslog.Destination {
	return &syslog.Destination{
		Enabled:     tools.BoolToString(d.Enabled.ValueBool()),
		Transport:   api.SelectedMap(d.Transport.ValueString()),
		Level:       api.SelectedMapList(tools.SetToStringSlice(d.Level)),
		Facility:    api.SelectedMapList(tools.SetToStringSlice(d.Facility)),
		Program:     api.SelectedMapList(tools.SetToStringSlice(d.Program)),
		Hostname:    d.Hostname.ValueString(),
		Certificate: api.SelectedMap(d.Certificate.ValueString()),
		Port:        tools.Int64ToString(d.Port.ValueInt64()),
		Rfc5424:     tools.BoolToString(d.Rfc5424.ValueBool()),
		Suppress:    tools.BoolToString(d.Suppress.ValueBool()),
		Description: d.Description.ValueString(),
	}
}

func convertDestinationStructToSchema(d *syslog.Destination) *destinationResourceModel {
	return &destinationResourceModel{
		Enabled:     types.BoolValue(tools.StringToBool(d.Enabled)),
		Transport:   types.StringValue(d.Transport.String()),
		Level:       tools.StringSliceToSet(d.Level),
		Facility:    tools.StringSliceToSet(d.Facility),
		Program:     tools.StringSliceToSet(d.Program),
		Hostname:    types.StringValue(d.Hostname),
		Certificate: types.StringValue(d.Certificate.String()),
		Port:        types.Int64Value(tools.StringToInt64(d.Port)),
		Rfc5424:     types.BoolValue(tools.StringToBool(d.Rfc5424)),
		Suppress:    types.BoolValue(tools.StringToBool(d.Suppress)),
		Description: types.StringValue(d.Description),
	}
}
