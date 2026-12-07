package dhcrelay

import (
	"regexp"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/dhcrelay"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var uuidRegexp = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// relayResourceModel describes the resource data model.
type relayResourceModel struct {
	Enabled      types.Bool   `tfsdk:"enabled"`
	Interface    types.String `tfsdk:"interface"`
	Destination  types.String `tfsdk:"destination"`
	AgentInfo    types.Bool   `tfsdk:"agent_info"`
	CircuitID    types.String `tfsdk:"circuit_id"`
	RemoteID     types.String `tfsdk:"remote_id"`
	CarpDependOn types.String `tfsdk:"carp_depend_on"`

	Id types.String `tfsdk:"id"`
}

func relayResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "DHCP relays: forward the DHCP requests of one interface to the servers of a destination. " +
			"Import takes the UUID of the relay (the `uuid` of `/api/dhcrelay/settings/searchRelay` entries).\n\n" +
			"Core allows one relay per interface and address family, so an interface can't have two IPv4 destinations. " +
			"A relay on an interface that serves DHCP itself (the DHCP server of the same interface) conflicts with it, so keep new relays disabled until that is checked.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether to enable this relay. Defaults to `true`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"interface": schema.StringAttribute{
				MarkdownDescription: "Logical identifier of the interface to relay for, e.g. `lan` or `opt3`. " +
					"To look it up by description, filter the `opnsense_interfaces_overview_all` data source.",
				Required:   true,
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"destination": schema.StringAttribute{
				MarkdownDescription: "UUID of the destination, e.g. `opnsense_dhcrelay_destination.<name>.id`.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(uuidRegexp, "must be the UUID of a destination"),
				},
			},
			"agent_info": schema.BoolAttribute{
				MarkdownDescription: "Whether to append the relay agent information option (option 82) to the requests. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"circuit_id": schema.StringAttribute{
				MarkdownDescription: "Circuit ID of the relay agent information option. Defaults to empty.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"remote_id": schema.StringAttribute{
				MarkdownDescription: "Remote ID of the relay agent information option. Defaults to empty.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"carp_depend_on": schema.StringAttribute{
				MarkdownDescription: "UUID of a CARP virtual IP: the relay runs only while that address is master. Defaults to empty.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the relay.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func convertRelaySchemaToStruct(d *relayResourceModel) (*dhcrelay.Relay, diag.Diagnostics) {
	return &dhcrelay.Relay{
		Enabled:      tools.BoolToString(d.Enabled.ValueBool()),
		Interface:    api.SelectedMap(d.Interface.ValueString()),
		Destination:  api.SelectedMap(d.Destination.ValueString()),
		AgentInfo:    tools.BoolToString(d.AgentInfo.ValueBool()),
		CircuitID:    d.CircuitID.ValueString(),
		RemoteID:     d.RemoteID.ValueString(),
		CarpDependOn: api.SelectedMap(d.CarpDependOn.ValueString()),
	}, nil
}

func convertRelayStructToSchema(d *dhcrelay.Relay) (*relayResourceModel, diag.Diagnostics) {
	return &relayResourceModel{
		Enabled:      types.BoolValue(tools.StringToBool(d.Enabled)),
		Interface:    types.StringValue(d.Interface.String()),
		Destination:  types.StringValue(d.Destination.String()),
		AgentInfo:    types.BoolValue(tools.StringToBool(d.AgentInfo)),
		CircuitID:    types.StringValue(d.CircuitID),
		RemoteID:     types.StringValue(d.RemoteID),
		CarpDependOn: types.StringValue(d.CarpDependOn.String()),
	}, nil
}
