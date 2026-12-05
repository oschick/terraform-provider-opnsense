package interfaces

import (
	"regexp"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/interfaces"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// assignmentResourceModel describes the resource data model.
type assignmentResourceModel struct {
	Device             types.String `tfsdk:"device"`
	Description        types.String `tfsdk:"description"`
	Enabled            types.Bool   `tfsdk:"enabled"`
	Lock               types.Bool   `tfsdk:"lock"`
	IPv4Type           types.String `tfsdk:"ipv4_type"`
	IPv4Address        types.String `tfsdk:"ipv4_address"`
	IPv4Gateway        types.String `tfsdk:"ipv4_gateway"`
	IPv6Type           types.String `tfsdk:"ipv6_type"`
	IPv6Address        types.String `tfsdk:"ipv6_address"`
	IPv6Gateway        types.String `tfsdk:"ipv6_gateway"`
	IPv6TrackInterface types.String `tfsdk:"ipv6_track_interface"`
	IPv6TrackPrefixID  types.String `tfsdk:"ipv6_track_prefix_id"`

	Id types.String `tfsdk:"id"`
}

// Option keys of core's type4 and type6 fields (NetworkInterface.xml).
var (
	ipv4Types = []string{"", "staticv4", "dhcp", "pppoe", "ppp", "pptp", "l2tp"}
	ipv6Types = []string{"", "staticv6", "dhcp6", "linklocal", "slaac", "6rd", "6to4", "idassoc6", "track6", "pppoev6"}
)

func optionalString(desc string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: desc + " Defaults to `\"\"`.",
		Optional:            true,
		Computed:            true,
		Default:             stringdefault.StaticString(""),
		Validators:          validators,
	}
}

func assignmentResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Assigns a device to an interface (Interfaces: Assignments) and sets its IPv4 and IPv6 configuration, through the interface assignment API of OPNsense 26.7 and later.\n\n" +
			"~> **Lockout guard.** The `wan`, `lan` and `wwan` assignments can be imported and read, but changing or deleting them needs `allow_core_interfaces = true` on the provider. Any interface whose key or device is listed in the provider's `protected_interfaces` is refused for every operation, including import and refresh. List there the key of the interface that carries the provider's own API path, its device, and the parent (trunk) device of that device. Before every write the provider reads the live assignment and checks its key and device again, so a stale plan or `-refresh=false` can't bypass the guard.\n\n" +
			"~> **Applying a change** resets and reconfigures only the changed interface, but it also has effects beyond it: gateway monitoring (dpinger) restarts, which can trigger a gateway-group failover; the DHCP and router-advertisement services and dnsmasq restart; Unbound restarts, a brief DNS outage for every network it serves; IPsec, OpenVPN and dynamic DNS are reconfigured for the interface; and the firewall filter reloads. Changes to `description` or `lock` alone are saved without an apply.\n\n" +
			"~> **Queued changes.** OPNsense queues assignment changes, and one apply activates everything queued. As a best effort, a write is refused while anything is queued already. After its own write the provider looks at the queue again and applies only when the queue holds nothing but this interface; if saving queued other interfaces as well, it stops without applying and names them. A gap between the check and the write remains when other clients write at the same time.\n\n" +
			"-> **Recovery after a failed or refused apply.** The change stays queued, and refresh reports an error for an interface with a queued change instead of showing it as clean. Open Interfaces: Assignments in the web UI, review the queued changes, and revert them (or apply them once they are understood), then run the plan again. If an apply cut access, restore the previous configuration with the console menu's backup restore, or from System: Configuration: History once the web UI is reachable.\n\n" +
			"~> **Deleting** unassigns the interface: OPNsense deletes the firewall and NAT rules that use only this interface and removes it from the others. It is refused while `lock` is set (the default), and while the interface is a member of an interface group, bridge, GRE or GIF tunnel.\n\n" +
			"-> Settings not covered here (DHCP client options, MTU, MAC address, hardware offloading, blocking of private and bogon networks) keep their values on update and take OPNsense's defaults on create. Applying an update drops legacy advanced DHCP client overrides, as the web UI does.",
		Attributes: map[string]schema.Attribute{
			"device": schema.StringAttribute{
				MarkdownDescription: "Device to assign, e.g. `vtnet2` or `vlan0.20`. Changing it relinks the interface in place.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": optionalString("Description of the interface. Letters, digits and underscores only, and unique across interfaces.",
				stringvalidator.RegexMatches(regexp.MustCompile(`^[A-Za-z0-9_]{0,255}$`), "must contain only letters, digits and underscores")),
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable the interface. Defaults to `true`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"lock": schema.BoolAttribute{
				MarkdownDescription: "Prevent removal of the interface, as in the web UI. Deleting the resource is refused while it is set, so apply `lock = false` before a destroy. Defaults to `true`, core's default.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"ipv4_type": optionalString("IPv4 configuration type. One of `\"\"` (none), `staticv4`, `dhcp`, `pppoe`, `ppp`, `pptp`, `l2tp`; the point-to-point types need a matching PPP device.",
				stringvalidator.OneOf(ipv4Types...)),
			"ipv4_address": optionalString("Static IPv4 address with prefix length, e.g. `192.0.2.1/24`. Required with `ipv4_type = \"staticv4\"`, not allowed otherwise."),
			"ipv4_gateway": optionalString("Name of the IPv4 upstream gateway for a static configuration; it must belong to this interface."),
			"ipv6_type": optionalString("IPv6 configuration type. One of `\"\"` (none), `staticv6`, `dhcp6`, `linklocal`, `slaac`, `6rd`, `6to4`, `idassoc6`, `track6`, `pppoev6`.",
				stringvalidator.OneOf(ipv6Types...)),
			"ipv6_address":         optionalString("Static IPv6 address with prefix length, e.g. `2001:db8::1/64`. Required with `ipv6_type = \"staticv6\"`, not allowed otherwise."),
			"ipv6_gateway":         optionalString("Name of the IPv6 upstream gateway for a static configuration; it must belong to this interface."),
			"ipv6_track_interface": optionalString("Parent interface key whose delegated prefix is used, for `ipv6_type` `idassoc6` or `track6` only. A core interface (`wan`, `lan`, `wwan`) needs `allow_core_interfaces = true`, and a protected interface is refused, since applying can restart its DHCPv6 client."),
			"ipv6_track_prefix_id": optionalString("Prefix ID within the delegated prefix, for `idassoc6` or `track6`, as a lowercase hex number of at most 16 digits without leading zeros, e.g. `0x0` or `0x1f`; `\"\"` means unset.",
				stringvalidator.RegexMatches(regexp.MustCompile(`^(0x0|0x[1-9a-f][0-9a-f]{0,15})?$`), "must be a lowercase hex number such as 0x0 or 0x1f, without leading zeros")),
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Interface key, e.g. `opt3`. Import with this key.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func convertAssignmentSchemaToStruct(d *assignmentResourceModel) *interfaces.Assignment {
	return &interfaces.Assignment{
		Description:    d.Description.ValueString(),
		Device:         api.SelectedMap(d.Device.ValueString()),
		Enable:         tools.BoolToString(d.Enabled.ValueBool()),
		Lock:           tools.BoolToString(d.Lock.ValueBool()),
		IPv4Type:       api.SelectedMap(d.IPv4Type.ValueString()),
		IPv4Address:    d.IPv4Address.ValueString(),
		IPv4Gateway:    api.SelectedMap(d.IPv4Gateway.ValueString()),
		IPv6Type:       api.SelectedMap(d.IPv6Type.ValueString()),
		IPv6Address:    d.IPv6Address.ValueString(),
		IPv6Gateway:    api.SelectedMap(d.IPv6Gateway.ValueString()),
		TrackInterface: api.SelectedMap(d.IPv6TrackInterface.ValueString()),
		TrackPrefixID:  d.IPv6TrackPrefixID.ValueString(),
	}
}

func convertAssignmentStructToSchema(s *interfaces.Assignment, id string) *assignmentResourceModel {
	return &assignmentResourceModel{
		Id:                 types.StringValue(id),
		Device:             types.StringValue(s.Device.String()),
		Description:        types.StringValue(s.Description),
		Enabled:            types.BoolValue(tools.StringToBool(s.Enable)),
		Lock:               types.BoolValue(tools.StringToBool(s.Lock)),
		IPv4Type:           types.StringValue(s.IPv4Type.String()),
		IPv4Address:        types.StringValue(s.IPv4Address),
		IPv4Gateway:        types.StringValue(s.IPv4Gateway.String()),
		IPv6Type:           types.StringValue(s.IPv6Type.String()),
		IPv6Address:        types.StringValue(s.IPv6Address),
		IPv6Gateway:        types.StringValue(s.IPv6Gateway.String()),
		IPv6TrackInterface: types.StringValue(s.TrackInterface.String()),
		IPv6TrackPrefixID:  types.StringValue(s.TrackPrefixID),
	}
}
