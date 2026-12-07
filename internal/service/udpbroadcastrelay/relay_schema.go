package udpbroadcastrelay

import (
	"context"
	"regexp"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/udpbroadcastrelay"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var ipv4Regexp = regexp.MustCompile(`^(?:(?:25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\.){3}(?:25[0-4]|2[0-5][0-9]|[01]?[0-9][0-9]?)$`)

// relayResourceModel describes the resource data model.
type relayResourceModel struct {
	Enabled          types.Bool   `tfsdk:"enabled"`
	Interfaces       types.Set    `tfsdk:"interfaces"`
	MulticastAddress types.Set    `tfsdk:"multicast_addresses"`
	SourceAddress    types.String `tfsdk:"source_address"`
	ListenPort       types.Int64  `tfsdk:"listen_port"`
	InstanceID       types.Int64  `tfsdk:"instance_id"`
	RevertTTL        types.Bool   `tfsdk:"revert_ttl"`
	Description      types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

func relayResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "UDP broadcast relays (`os-udpbroadcastrelay` plugin): relay UDP broadcast and multicast traffic, such as SSDP discovery, between interfaces. " +
			"Import takes the UUID of the relay (the `uuid` of `/api/udpbroadcastrelay/settings/searchRelay` entries).\n\n" +
			"The plugin's settings controller reloads the service on every write. It requires a unique `instance_id` and a unique `listen_port` across all relays, " +
			"so two relays can't share a port.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether to enable this relay. Defaults to `true`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"interfaces": schema.SetAttribute{
				MarkdownDescription: "Logical identifiers of the interfaces to relay between, e.g. `lan` and `opt3`; at least two. The order does not matter.",
				Required:            true,
				ElementType:         types.StringType,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(2),
					setvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1)),
				},
			},
			"multicast_addresses": schema.SetAttribute{
				MarkdownDescription: "Multicast or broadcast addresses to relay, e.g. `239.255.255.250` for SSDP. Defaults to none.",
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Default:             setdefault.StaticValue(tools.EmptySetValue(types.StringType)),
			},
			"source_address": schema.StringAttribute{
				MarkdownDescription: "IPv4 address to use as the source of the relayed packets, to spoof for example the address of a device. Defaults to empty, which keeps the original source.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				Validators: []validator.String{
					stringvalidator.Any(stringvalidator.OneOf(""), stringvalidator.RegexMatches(ipv4Regexp, "must be an IPv4 address")),
				},
			},
			"listen_port": schema.Int64Attribute{
				MarkdownDescription: "UDP port to listen on and relay, 1 to 65535. It must be unique across all relays.",
				Required:            true,
				Validators:          []validator.Int64{int64validator.Between(1, 65535)},
			},
			"instance_id": schema.Int64Attribute{
				MarkdownDescription: "Instance ID of the relay, 1 to 63. It must be unique across all relays.",
				Required:            true,
				Validators:          []validator.Int64{int64validator.Between(1, 63)},
			},
			"revert_ttl": schema.BoolAttribute{
				MarkdownDescription: "Whether to revert the TTL of the relayed packets to the original value. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description for your reference: up to 255 characters of letters, digits, spaces and `.,_`. Defaults to empty.",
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

func convertRelaySchemaToStruct(ctx context.Context, d *relayResourceModel) (*udpbroadcastrelay.Relay, diag.Diagnostics) {
	var interfaces, multicast []string
	diags := d.Interfaces.ElementsAs(ctx, &interfaces, false)
	diags.Append(d.MulticastAddress.ElementsAs(ctx, &multicast, false)...)

	return &udpbroadcastrelay.Relay{
		Enabled:          tools.BoolToString(d.Enabled.ValueBool()),
		Interfaces:       api.SelectedMapList(interfaces),
		MulticastAddress: api.SelectedMapList(multicast),
		SourceAddress:    d.SourceAddress.ValueString(),
		ListenPort:       tools.Int64ToString(d.ListenPort.ValueInt64()),
		InstanceID:       tools.Int64ToString(d.InstanceID.ValueInt64()),
		RevertTTL:        tools.BoolToString(d.RevertTTL.ValueBool()),
		Description:      d.Description.ValueString(),
	}, diags
}

func convertRelayStructToSchema(d *udpbroadcastrelay.Relay) (*relayResourceModel, diag.Diagnostics) {
	// An empty list comes back as one empty key; the helper skips it.
	return &relayResourceModel{
		Enabled:          types.BoolValue(tools.StringToBool(d.Enabled)),
		Interfaces:       tools.StringSliceToSet(d.Interfaces),
		MulticastAddress: tools.StringSliceToSet(d.MulticastAddress),
		SourceAddress:    types.StringValue(d.SourceAddress),
		ListenPort:       types.Int64Value(tools.StringToInt64(d.ListenPort)),
		InstanceID:       types.Int64Value(tools.StringToInt64(d.InstanceID)),
		RevertTTL:        types.BoolValue(tools.StringToBool(d.RevertTTL)),
		Description:      types.StringValue(d.Description),
	}, nil
}
