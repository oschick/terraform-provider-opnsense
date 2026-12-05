package quagga

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/quagga"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// bgpNeighborResourceModel describes the resource data model.
type bgpNeighborResourceModel struct {
	Enabled               types.Bool   `tfsdk:"enabled"`
	Description           types.String `tfsdk:"description"`
	PeerIP                types.String `tfsdk:"peer_ip"`
	RemoteAS              types.Int64  `tfsdk:"remote_as"`
	Password              types.String `tfsdk:"md5_password"`
	Weight                types.Int64  `tfsdk:"weight"`
	LocalIP               types.String `tfsdk:"local_ip"`
	UpdateSource          types.String `tfsdk:"update_source"`
	LinkLocalInterface    types.String `tfsdk:"link_local_interface"`
	NextHopSelf           types.Bool   `tfsdk:"next_hop_self"`
	NextHopSelfAll        types.Bool   `tfsdk:"next_hop_self_all"`
	MultiHop              types.Bool   `tfsdk:"multi_hop"`
	MultiProtocol         types.Bool   `tfsdk:"multi_protocol"`
	RRClient              types.Bool   `tfsdk:"rr_client"`
	BFD                   types.Bool   `tfsdk:"bfd"`
	KeepAlive             types.Int64  `tfsdk:"keep_alive"`
	HoldDown              types.Int64  `tfsdk:"hold_down"`
	ConnectTimer          types.Int64  `tfsdk:"connect_timer"`
	DefaultRoute          types.Bool   `tfsdk:"default_route"`
	ASOverride            types.Bool   `tfsdk:"as_override"`
	DisableConnectedCheck types.Bool   `tfsdk:"disable_connected_check"`
	AttributeUnchanged    types.String `tfsdk:"attribute_unchanged"`
	PrefixListIn          types.String `tfsdk:"prefix_list_in"`
	PrefixListOut         types.String `tfsdk:"prefix_list_out"`
	RouteMapIn            types.String `tfsdk:"route_map_in"`
	RouteMapOut           types.String `tfsdk:"route_map_out"`

	// Fields below are Optional and Computed without a static default: an
	// unset attribute keeps the live value (see the schema comment).
	RemoteASMode               types.String `tfsdk:"remote_as_mode"`
	LocalAS                    types.String `tfsdk:"localas"`
	SoftReconfigurationInbound types.Bool   `tfsdk:"soft_reconfiguration_inbound"`
	RemovePrivateAS            types.String `tfsdk:"removeprivateas"`
	AllowASIn                  types.String `tfsdk:"allowas_in"`
	Capabilities               types.Set    `tfsdk:"capabilities"`
	PeerGroup                  types.String `tfsdk:"peergroup"`

	Id types.String `tfsdk:"id"`
}

func quaggaBGPNeighborResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Configure neighbors for BGP.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable this neighbor. Defaults to `true`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "An optional description for this neighbor. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"peer_ip": schema.StringAttribute{
				MarkdownDescription: "The IP of your neighbor.",
				Required:            true,
			},
			"remote_as": schema.Int64Attribute{
				MarkdownDescription: "The neighbor AS.",
				Required:            true,
			},
			"md5_password": schema.StringAttribute{
				Sensitive:           true,
				MarkdownDescription: "The password for BGP authentication. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"weight": schema.Int64Attribute{
				MarkdownDescription: "Specify a default weight value for the neighbor’s routes. Defaults to `-1`.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(-1),
			},
			"local_ip": schema.StringAttribute{
				MarkdownDescription: "The local IP connecting to the neighbor. This is only required for BGP authentication. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"update_source": schema.StringAttribute{
				MarkdownDescription: "Physical name of the IPv4 interface facing the peer. Must be a valid OPNsense interface in lowercase (e.g. `wan`). Please refer to the FRR documentation for more information. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"link_local_interface": schema.StringAttribute{
				MarkdownDescription: "Interface to use for IPv6 link-local neighbours. Must be a valid OPNsense interface in lowercase (e.g. `wan`). Please refer to the FRR documentation for more information. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"next_hop_self": schema.BoolAttribute{
				MarkdownDescription: "Enable the next-hop-self command. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"next_hop_self_all": schema.BoolAttribute{
				MarkdownDescription: "Add the parameter \"all\" after next-hop-self command. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"multi_hop": schema.BoolAttribute{
				MarkdownDescription: "Enable multi-hop. Specifying ebgp-multihop allows sessions with eBGP neighbors to establish when they are multiple hops away. When the neighbor is not directly connected and this knob is not enabled, the session will not establish. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"multi_protocol": schema.BoolAttribute{
				MarkdownDescription: "Mark this neighbor as multiprotocol capable per RFC 2283. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"rr_client": schema.BoolAttribute{
				MarkdownDescription: "Enable route reflector client. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"bfd": schema.BoolAttribute{
				MarkdownDescription: "Enable BFD support for this neighbor. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"keep_alive": schema.Int64Attribute{
				MarkdownDescription: "Enable Keepalive timer to check if the neighbor is still up. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"hold_down": schema.Int64Attribute{
				MarkdownDescription: "The time in seconds when a neighbor is considered dead. This is usually 3 times the keepalive timer. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"connect_timer": schema.Int64Attribute{
				MarkdownDescription: "The time in seconds how fast a neighbor tries to reconnect. Defaults to `-1`.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(-1),
			},
			"default_route": schema.BoolAttribute{
				MarkdownDescription: "Enable to send Defaultroute. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"as_override": schema.BoolAttribute{
				MarkdownDescription: "Override AS number of the originating router with the local AS number. This command is only allowed for eBGP peers. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"disable_connected_check": schema.BoolAttribute{
				MarkdownDescription: "Enable to allow peerings between directly connected eBGP peers using loopback addresses. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"attribute_unchanged": schema.StringAttribute{
				MarkdownDescription: "Specify attribute to be left unchanged when sending advertisements to a peer. Read more at FRR documentation. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				Validators: []validator.String{
					stringvalidator.OneOf("", "as-path", "next-hop", "med"),
				},
			},
			"prefix_list_in": schema.StringAttribute{
				MarkdownDescription: "The prefix list ID for inbound direction. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"prefix_list_out": schema.StringAttribute{
				MarkdownDescription: "The prefix list ID for outbound direction. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"route_map_in": schema.StringAttribute{
				MarkdownDescription: "The route map ID for inbound direction. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"route_map_out": schema.StringAttribute{
				MarkdownDescription: "The route map ID for outbound direction. Defaults to `\"\"`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			// remote_as_mode .. peergroup: Optional and Computed with
			// UseStateForUnknown and no static default. OPNsense's set call
			// takes every field, so an unset attribute carries the value from
			// state (filled from the live object on read, import and after
			// each write) into the plan and is sent back unchanged instead of
			// overwriting live values with empty ones. On create, an unset
			// attribute is sent empty and the resource reads back the
			// resulting values.
			"remote_as_mode": schema.StringAttribute{
				MarkdownDescription: "How the remote AS is given (the option key OPNsense uses for the `remote_as` field). Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"localas": schema.StringAttribute{
				MarkdownDescription: "Local AS number to present to this neighbor (e.g. `\"65010\"`). Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"soft_reconfiguration_inbound": schema.BoolAttribute{
				MarkdownDescription: "Store received routes unmodified to allow inbound policy changes without resetting the session. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"removeprivateas": schema.StringAttribute{
				MarkdownDescription: "Remove private AS numbers from outbound updates (option key). Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"allowas_in": schema.StringAttribute{
				MarkdownDescription: "Accept routes whose AS path contains the local AS (option key). Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"capabilities": schema.SetAttribute{
				MarkdownDescription: "Capability options (option keys) enabled for this neighbor. Unset keeps the live value.",
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseStateForUnknown(),
				},
			},
			"peergroup": schema.StringAttribute{
				MarkdownDescription: "The peer group (option key) this neighbor belongs to. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the neighbor.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func bgpNeighborDataSourceSchema() dschema.Schema {
	return dschema.Schema{
		MarkdownDescription: "Configure neighbors for BGP.",

		Attributes: map[string]dschema.Attribute{
			"id": dschema.StringAttribute{
				MarkdownDescription: "UUID of the resource.",
				Required:            true,
			},
			"enabled": dschema.BoolAttribute{
				MarkdownDescription: "Enable this neighbor.",
				Computed:            true,
			},
			"description": dschema.StringAttribute{
				MarkdownDescription: "An optional description for this neighbor.",
				Computed:            true,
			},
			"peer_ip": dschema.StringAttribute{
				MarkdownDescription: "The IP of your neighbor.",
				Computed:            true,
			},
			"remote_as": dschema.Int64Attribute{
				MarkdownDescription: "The neighbor AS.",
				Computed:            true,
			},
			"md5_password": dschema.StringAttribute{
				Sensitive:           true,
				MarkdownDescription: "The password for BGP authentication.",
				Computed:            true,
			},
			"weight": dschema.Int64Attribute{
				MarkdownDescription: "Specify a default weight value for the neighbor’s routes.",
				Computed:            true,
			},
			"local_ip": dschema.StringAttribute{
				MarkdownDescription: "The local IP connecting to the neighbor. This is only required for BGP authentication.",
				Computed:            true,
			},
			"update_source": dschema.StringAttribute{
				MarkdownDescription: "Physical name of the IPv4 interface facing the peer. Must be a valid OPNsense interface in lowercase (e.g. `wan`). Please refer to the FRR documentation for more information.",
				Computed:            true,
			},
			"link_local_interface": dschema.StringAttribute{
				MarkdownDescription: "Interface to use for IPv6 link-local neighbours. Must be a valid OPNsense interface in lowercase (e.g. `wan`). Please refer to the FRR documentation for more information.",
				Computed:            true,
			},
			"next_hop_self": dschema.BoolAttribute{
				MarkdownDescription: "Enable the next-hop-self command.",
				Computed:            true,
			},
			"next_hop_self_all": dschema.BoolAttribute{
				MarkdownDescription: "Add the parameter \"all\" after next-hop-self command.",
				Computed:            true,
			},
			"multi_hop": dschema.BoolAttribute{
				MarkdownDescription: "Enable multi-hop. Specifying ebgp-multihop allows sessions with eBGP neighbors to establish when they are multiple hops away. When the neighbor is not directly connected and this knob is not enabled, the session will not establish.",
				Computed:            true,
			},
			"multi_protocol": dschema.BoolAttribute{
				MarkdownDescription: "Mark this neighbor as multiprotocol capable per RFC 2283.",
				Computed:            true,
			},
			"rr_client": dschema.BoolAttribute{
				MarkdownDescription: "Enable route reflector client.",
				Computed:            true,
			},
			"bfd": dschema.BoolAttribute{
				MarkdownDescription: "Enable BFD support for this neighbor.",
				Computed:            true,
			},
			"keep_alive": dschema.Int64Attribute{
				MarkdownDescription: "Enable Keepalive timer to check if the neighbor is still up.",
				Computed:            true,
			},
			"hold_down": dschema.Int64Attribute{
				MarkdownDescription: "The time in seconds when a neighbor is considered dead. This is usually 3 times the keepalive timer.",
				Computed:            true,
			},
			"connect_timer": dschema.Int64Attribute{
				MarkdownDescription: "The time in seconds how fast a neighbor tries to reconnect.",
				Computed:            true,
			},
			"default_route": dschema.BoolAttribute{
				MarkdownDescription: "Enable to send Defaultroute.",
				Computed:            true,
			},
			"as_override": dschema.BoolAttribute{
				MarkdownDescription: "Override AS number of the originating router with the local AS number. This command is only allowed for eBGP peers.",
				Computed:            true,
			},
			"disable_connected_check": dschema.BoolAttribute{
				MarkdownDescription: "Enable to allow peerings between directly connected eBGP peers using loopback addresses.",
				Computed:            true,
			},
			"attribute_unchanged": dschema.StringAttribute{
				MarkdownDescription: "Specify attribute to be left unchanged when sending advertisements to a peer. Read more at FRR documentation.",
				Computed:            true,
			},
			"prefix_list_in": dschema.StringAttribute{
				MarkdownDescription: "The prefix list ID for inbound direction.",
				Computed:            true,
			},
			"prefix_list_out": dschema.StringAttribute{
				MarkdownDescription: "The prefix list ID for outbound direction.",
				Computed:            true,
			},
			"route_map_in": dschema.StringAttribute{
				MarkdownDescription: "The route map ID for inbound direction.",
				Computed:            true,
			},
			"route_map_out": dschema.StringAttribute{
				MarkdownDescription: "The route map ID for outbound direction.",
				Computed:            true,
			},
			"remote_as_mode": dschema.StringAttribute{
				MarkdownDescription: "How the remote AS is given.",
				Computed:            true,
			},
			"localas": dschema.StringAttribute{
				MarkdownDescription: "Local AS number presented to this neighbor.",
				Computed:            true,
			},
			"soft_reconfiguration_inbound": dschema.BoolAttribute{
				MarkdownDescription: "Store received routes unmodified to allow inbound policy changes.",
				Computed:            true,
			},
			"removeprivateas": dschema.StringAttribute{
				MarkdownDescription: "Remove private AS numbers from outbound updates.",
				Computed:            true,
			},
			"allowas_in": dschema.StringAttribute{
				MarkdownDescription: "Accept routes whose AS path contains the local AS.",
				Computed:            true,
			},
			"peergroup": dschema.StringAttribute{
				MarkdownDescription: "The peer group this neighbor belongs to.",
				Computed:            true,
			},
			"capabilities": dschema.SetAttribute{
				MarkdownDescription: "Capability options enabled for this neighbor.",
				ElementType:         types.StringType,
				Computed:            true,
			},
		},
	}
}

func convertBGPNeighborSchemaToStruct(d *bgpNeighborResourceModel) (*quagga.BGPNeighbor, error) {
	return &quagga.BGPNeighbor{
		Enabled:               tools.BoolToString(d.Enabled.ValueBool()),
		Description:           d.Description.ValueString(),
		PeerIP:                d.PeerIP.ValueString(),
		RemoteAS:              tools.Int64ToString(d.RemoteAS.ValueInt64()),
		Password:              d.Password.ValueString(),
		Weight:                tools.Int64ToStringNegative(d.Weight.ValueInt64()),
		LocalIP:               d.LocalIP.ValueString(),
		UpdateSource:          api.SelectedMap(d.UpdateSource.ValueString()),
		LinkLocalInterface:    api.SelectedMap(d.LinkLocalInterface.ValueString()),
		NextHopSelf:           tools.BoolToString(d.NextHopSelf.ValueBool()),
		NextHopSelfAll:        tools.BoolToString(d.NextHopSelfAll.ValueBool()),
		MultiHop:              tools.BoolToString(d.MultiHop.ValueBool()),
		MultiProtocol:         tools.BoolToString(d.MultiProtocol.ValueBool()),
		RRClient:              tools.BoolToString(d.RRClient.ValueBool()),
		BFD:                   tools.BoolToString(d.BFD.ValueBool()),
		KeepAlive:             int64OrEmpty(d.KeepAlive),
		HoldDown:              int64OrEmpty(d.HoldDown),
		ConnectTimer:          tools.Int64ToStringNegative(d.ConnectTimer.ValueInt64()),
		DefaultRoute:          tools.BoolToString(d.DefaultRoute.ValueBool()),
		ASOverride:            tools.BoolToString(d.ASOverride.ValueBool()),
		DisableConnectedCheck: tools.BoolToString(d.DisableConnectedCheck.ValueBool()),
		AttributeUnchanged:    attributeUnchangedToList(d.AttributeUnchanged),
		PrefixListIn:          api.SelectedMap(d.PrefixListIn.ValueString()),
		PrefixListOut:         api.SelectedMap(d.PrefixListOut.ValueString()),
		RouteMapIn:            api.SelectedMap(d.RouteMapIn.ValueString()),
		RouteMapOut:           api.SelectedMap(d.RouteMapOut.ValueString()),

		RemoteASMode:               api.SelectedMap(d.RemoteASMode.ValueString()),
		LocalAS:                    d.LocalAS.ValueString(),
		SoftReconfigurationInbound: boolOrEmpty(d.SoftReconfigurationInbound),
		RemovePrivateAS:            api.SelectedMap(d.RemovePrivateAS.ValueString()),
		AllowASIn:                  api.SelectedMap(d.AllowASIn.ValueString()),
		Capabilities:               api.SelectedMapList(tools.SetToStringSlice(d.Capabilities)),
		PeerGroup:                  api.SelectedMap(d.PeerGroup.ValueString()),
	}, nil
}

// attributeUnchangedToList maps the single-string Terraform attribute to the
// API list. An unset (null, unknown or empty) value yields an empty list, not
// a list holding one empty string.
func attributeUnchangedToList(v types.String) api.SelectedMapList {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return api.SelectedMapList{}
	}
	return api.SelectedMapList{v.ValueString()}
}

func convertBGPNeighborStructToSchema(d *quagga.BGPNeighbor) (*bgpNeighborResourceModel, error) {
	return &bgpNeighborResourceModel{
		Enabled:               types.BoolValue(tools.StringToBool(d.Enabled)),
		Description:           types.StringValue(d.Description),
		PeerIP:                types.StringValue(d.PeerIP),
		RemoteAS:              types.Int64Value(tools.StringToInt64(d.RemoteAS)),
		Password:              types.StringValue(d.Password),
		Weight:                types.Int64Value(tools.StringToInt64(d.Weight)),
		LocalIP:               types.StringValue(d.LocalIP),
		UpdateSource:          types.StringValue(d.UpdateSource.String()),
		LinkLocalInterface:    types.StringValue(d.LinkLocalInterface.String()),
		NextHopSelf:           types.BoolValue(tools.StringToBool(d.NextHopSelf)),
		NextHopSelfAll:        types.BoolValue(tools.StringToBool(d.NextHopSelfAll)),
		MultiHop:              types.BoolValue(tools.StringToBool(d.MultiHop)),
		MultiProtocol:         types.BoolValue(tools.StringToBool(d.MultiProtocol)),
		RRClient:              types.BoolValue(tools.StringToBool(d.RRClient)),
		BFD:                   types.BoolValue(tools.StringToBool(d.BFD)),
		KeepAlive:             tools.StringToInt64Null(d.KeepAlive), // unset reads "": null, not -1
		HoldDown:              tools.StringToInt64Null(d.HoldDown),
		ConnectTimer:          types.Int64Value(tools.StringToInt64(d.ConnectTimer)),
		DefaultRoute:          types.BoolValue(tools.StringToBool(d.DefaultRoute)),
		ASOverride:            types.BoolValue(tools.StringToBool(d.ASOverride)),
		DisableConnectedCheck: types.BoolValue(tools.StringToBool(d.DisableConnectedCheck)),
		AttributeUnchanged:    types.StringValue(d.AttributeUnchanged.String()),
		PrefixListIn:          types.StringValue(d.PrefixListIn.String()),
		PrefixListOut:         types.StringValue(d.PrefixListOut.String()),
		RouteMapIn:            types.StringValue(d.RouteMapIn.String()),
		RouteMapOut:           types.StringValue(d.RouteMapOut.String()),

		RemoteASMode:               types.StringValue(d.RemoteASMode.String()),
		LocalAS:                    types.StringValue(d.LocalAS),
		SoftReconfigurationInbound: types.BoolValue(tools.StringToBool(d.SoftReconfigurationInbound)),
		RemovePrivateAS:            types.StringValue(d.RemovePrivateAS.String()),
		AllowASIn:                  types.StringValue(d.AllowASIn.String()),
		Capabilities:               tools.StringSliceToSet([]string(d.Capabilities)),
		PeerGroup:                  types.StringValue(d.PeerGroup.String()),
	}, nil
}

// int64OrEmpty and boolOrEmpty send an empty string for an unknown or null
// value (an unset attribute on create) so OPNsense applies its own default,
// instead of the zero value.
func int64OrEmpty(v types.Int64) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return tools.Int64ToString(v.ValueInt64())
}

func boolOrEmpty(v types.Bool) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return tools.BoolToString(v.ValueBool())
}
