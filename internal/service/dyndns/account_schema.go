package dyndns

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/dyndns"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// accountResourceModel describes the resource data model.
type accountResourceModel struct {
	Enabled        types.Bool   `tfsdk:"enabled"`
	Service        types.String `tfsdk:"service"`
	Protocol       types.String `tfsdk:"protocol"`
	Server         types.String `tfsdk:"server"`
	Username       types.String `tfsdk:"username"`
	Password       types.String `tfsdk:"password"`
	ResourceId     types.String `tfsdk:"resource_id"`
	Hostnames      types.Set    `tfsdk:"hostnames"`
	Wildcard       types.Bool   `tfsdk:"wildcard"`
	Zone           types.String `tfsdk:"zone"`
	Checkip        types.String `tfsdk:"checkip"`
	DynIpv6Host    types.String `tfsdk:"dynipv6host"`
	CheckipTimeout types.Int64  `tfsdk:"checkip_timeout"`
	ForceSsl       types.Bool   `tfsdk:"force_ssl"`
	Ttl            types.Int64  `tfsdk:"ttl"`
	Interface      types.String `tfsdk:"interface"`
	Description    types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

func accountResourceSchema() schema.Schema {
	// optString is Optional and Computed: unset keeps the live value.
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

	return schema.Schema{
		MarkdownDescription: "Dynamic DNS (ddclient) accounts. Each account updates its hostnames at a provider when the address found by `checkip` changes. " +
			"The ddclient general settings are not part of this resource.\n\n" +
			"~> **Password.** OPNsense never returns the password. The provider keeps the configured value in state and never reads it back, " +
			"so a password changed on the firewall is invisible to a plan. Removing `password` from the configuration does not clear it on the firewall. " +
			"An update sends the password only when its configured value changed; otherwise OPNsense keeps the stored one. " +
			"An imported account has no `password` in state; setting it sends it on the next apply.\n\n" +
			"Known limitation: when OPNsense saves a change but the service reconfigure then fails, the apply reports the error and the next plan shows no change, so the reconfigure is not retried; run it from the OPNsense GUI or change the object again.",

		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable this account.",
				Required:            true,
			},
			"service": schema.StringAttribute{
				MarkdownDescription: "Update provider, e.g. `cloudflare`, `dynu` or `custom`. With `custom`, set `protocol` and `server`.",
				Required:            true,
			},
			"protocol":    optString("Update protocol for `service = \"custom\"`, e.g. `dyndns2`."),
			"server":      optString("Update server for `service = \"custom\"`, or an override for the provider's default."),
			"username":    optString("Username or account identifier at the provider."),
			"resource_id": optString("Provider resource identifier, e.g. a record or zone ID, for providers that need one."),
			"password": schema.StringAttribute{
				MarkdownDescription: "Password or API token. Sensitive and stored in state; see the note on this resource: it can't be read back, can't be cleared from configuration, and a change made on the firewall is invisible. During adoption, verify the value before the first apply after an import: a wrong non-empty value overwrites the working live token, and the plan shows only `(sensitive value)`.",
				Optional:            true,
				Sensitive:           true,
			},
			"hostnames": schema.SetAttribute{
				ElementType:         types.StringType,
				MarkdownDescription: "Hostnames to update. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseStateForUnknown(),
				},
			},
			"wildcard": schema.BoolAttribute{
				MarkdownDescription: "Update the wildcard record too.",
				Required:            true,
			},
			"zone": optString("DNS zone, for providers that need it."),
			"checkip": schema.StringAttribute{
				MarkdownDescription: "How the current address is found: `if` (read it from `interface`) or the option value of a web check service, e.g. `web_ipify-ipv4` (the value the GUI option stores, not an XML element name). `interface` is required for `if`.",
				Required:            true,
			},
			"dynipv6host": optString("IPv6 interface identifier (host part) appended to the interface prefix for IPv6 updates."),
			"checkip_timeout": schema.Int64Attribute{
				MarkdownDescription: "Timeout in seconds for the address check.",
				Required:            true,
			},
			"force_ssl": schema.BoolAttribute{
				MarkdownDescription: "Force SSL for the update.",
				Required:            true,
			},
			"ttl": schema.Int64Attribute{
				MarkdownDescription: "TTL of the updated record in seconds.",
				Required:            true,
			},
			"interface":   optString("Interface to read the address from. Required when `checkip` is `if`."),
			"description": optString("Description for your reference."),
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the account.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// checkipNeedsInterface reports a configuration where checkip is "if" and the
// interface is unset or empty. Unknown values are not judged.
func checkipNeedsInterface(checkip, iface types.String) bool {
	return !checkip.IsUnknown() && checkip.ValueString() == "if" && (iface.IsNull() || (!iface.IsUnknown() && iface.ValueString() == ""))
}

// passwordToSend returns the password for an update: the planned value when it
// differs from the prior state, otherwise "" so core keeps the stored one.
func passwordToSend(plan, prior types.String) string {
	if plan.Equal(prior) {
		return ""
	}
	return plan.ValueString()
}

// convertAccountSchemaToStruct builds the write payload. current_ip and
// current_mtime are volatile and read-only in core; they are sent empty.
func convertAccountSchemaToStruct(d *accountResourceModel, password string) *dyndns.Account {
	return &dyndns.Account{
		Enabled:        tools.BoolToString(d.Enabled.ValueBool()),
		Service:        api.SelectedMap(d.Service.ValueString()),
		Protocol:       api.SelectedMap(d.Protocol.ValueString()),
		Server:         d.Server.ValueString(),
		Username:       d.Username.ValueString(),
		Password:       password,
		ResourceId:     d.ResourceId.ValueString(),
		Hostnames:      api.SelectedMapList(tools.SetToStringSlice(d.Hostnames)),
		Wildcard:       tools.BoolToString(d.Wildcard.ValueBool()),
		Zone:           d.Zone.ValueString(),
		Checkip:        api.SelectedMap(d.Checkip.ValueString()),
		DynIpv6Host:    d.DynIpv6Host.ValueString(),
		CheckipTimeout: tools.Int64ToString(d.CheckipTimeout.ValueInt64()),
		ForceSsl:       tools.BoolToString(d.ForceSsl.ValueBool()),
		Ttl:            tools.Int64ToString(d.Ttl.ValueInt64()),
		Interface:      api.SelectedMap(d.Interface.ValueString()),
		Description:    d.Description.ValueString(),
	}
}

// convertAccountStructToSchema leaves Password null; callers set it, because
// core never returns it.
func convertAccountStructToSchema(d *dyndns.Account) *accountResourceModel {
	return &accountResourceModel{
		Enabled:        types.BoolValue(tools.StringToBool(d.Enabled)),
		Service:        types.StringValue(d.Service.String()),
		Protocol:       types.StringValue(d.Protocol.String()),
		Server:         types.StringValue(d.Server),
		Username:       types.StringValue(d.Username),
		Password:       types.StringNull(),
		ResourceId:     types.StringValue(d.ResourceId),
		Hostnames:      tools.StringSliceToSet(d.Hostnames),
		Wildcard:       types.BoolValue(tools.StringToBool(d.Wildcard)),
		Zone:           types.StringValue(d.Zone),
		Checkip:        types.StringValue(d.Checkip.String()),
		DynIpv6Host:    types.StringValue(d.DynIpv6Host),
		CheckipTimeout: types.Int64Value(tools.StringToInt64(d.CheckipTimeout)),
		ForceSsl:       types.BoolValue(tools.StringToBool(d.ForceSsl)),
		Ttl:            types.Int64Value(tools.StringToInt64(d.Ttl)),
		Interface:      types.StringValue(d.Interface.String()),
		Description:    types.StringValue(d.Description),
	}
}
