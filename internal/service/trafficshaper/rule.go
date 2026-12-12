package trafficshaper

import (
	"context"
	"net/netip"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/trafficshaper"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &ruleResource{}
var _ resource.ResourceWithConfigure = &ruleResource{}
var _ resource.ResourceWithImportState = &ruleResource{}

// ruleResource defines the resource implementation.
type ruleResource struct {
	*crud[trafficshaper.Rule, ruleResourceModel]
}

func newRuleResource() resource.Resource {
	return &ruleResource{&crud[trafficshaper.Rule, ruleResourceModel]{
		kind: "rule",
		add: func(ctx context.Context, c *trafficshaper.Controller, s *trafficshaper.Rule) (string, error) {
			return c.AddRule(ctx, s)
		},
		get: func(ctx context.Context, c *trafficshaper.Controller, id string) (*trafficshaper.Rule, error) {
			return c.GetRule(ctx, id)
		},
		update: func(ctx context.Context, c *trafficshaper.Controller, id string, s *trafficshaper.Rule) error {
			return c.UpdateRule(ctx, id, s)
		},
		del: func(ctx context.Context, c *trafficshaper.Controller, id string) error {
			return c.DeleteRule(ctx, id)
		},
		toStruct: convertRuleSchemaToStruct,
		toModel:  convertRuleStructToSchema,
	}}
}

func (r *ruleResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trafficshaper_rule"
}

func (r *ruleResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = ruleResourceSchema()
}

// ruleResourceModel describes the resource data model. The interface2, iplen, dscp and origin of core are not mapped.
type ruleResourceModel struct {
	Enabled        types.Bool   `tfsdk:"enabled"`
	Sequence       types.Int64  `tfsdk:"sequence"`
	Interface      types.String `tfsdk:"interface"`
	Proto          types.String `tfsdk:"proto"`
	Source         types.Set    `tfsdk:"source"`
	SourceNot      types.Bool   `tfsdk:"source_not"`
	SrcPort        types.String `tfsdk:"src_port"`
	Destination    types.Set    `tfsdk:"destination"`
	DestinationNot types.Bool   `tfsdk:"destination_not"`
	DstPort        types.String `tfsdk:"dst_port"`
	Direction      types.String `tfsdk:"direction"`
	Target         types.String `tfsdk:"target"`
	Description    types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

// Option values of core's TrafficShaper.xml (stable/26.7), rules.rule.
var (
	protoValues     = []string{"ip", "ip4", "ip6", "udp", "tcp", "tcp_ack", "tcp_ack_not", "icmp", "ipv6-icmp", "igmp", "esp", "ah", "gre"} // lines 245-257
	directionValues = []string{"", "in", "out"}                                                                                             // blank is both directions
)

// networkValue accepts `any` or a lowercase canonical CIDR, a host as /32 or /128, so that the value OPNsense returns
// equals the value sent. Aliases are rejected: shaper rules take networks.
type networkValue struct{}

func (networkValue) Description(context.Context) string {
	return "value must be `any` or a canonical CIDR such as 192.0.2.10/32"
}

func (v networkValue) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (networkValue) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v := req.ConfigValue.ValueString()
	if v == "any" {
		return
	}
	if p, err := netip.ParsePrefix(v); err != nil || p.String() != v {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid network", "Expected `any` or a lowercase canonical CIDR such as 192.0.2.10/32 or 2001:db8::/32; aliases are not accepted.")
	}
}

// anyAlone rejects `any` next to other entries: core exempts only an exact `any` from network validation.
type anyAlone struct{}

func (anyAlone) Description(context.Context) string {
	return "`any` cannot be combined with other entries"
}

func (v anyAlone) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (anyAlone) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || len(req.ConfigValue.Elements()) < 2 {
		return
	}
	for _, e := range req.ConfigValue.Elements() {
		if v, ok := e.(types.String); ok && v.ValueString() == "any" {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid network", "`any` cannot be combined with other entries.")
			return
		}
	}
}

func networkSetAttr(description string) schema.SetAttribute {
	return schema.SetAttribute{
		MarkdownDescription: description + " Each entry is `any` or a lowercase canonical CIDR (a host as `/32`); aliases are not accepted. Core's default is `[\"any\"]`.", // lines 267, 282
		ElementType:         types.StringType,
		Optional:            true,
		Computed:            true,
		Default:             setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{types.StringValue("any")})),
		Validators:          []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(networkValue{}), anyAlone{}},
	}
}

func portAttr(description string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description + " A port, a port range or `any`; service names must be lowercase. Core's default is `any`.", // lines 278, 293
		Optional:            true,
		Computed:            true,
		Default:             stringdefault.StaticString("any"),
	}
}

func ruleResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Traffic shaper rules of OPNsense core (Firewall > Shaper > Rules, rendered as `ipfw`). A rule assigns matching traffic to a pipe or queue. Import takes the UUID of the rule.\n\n" +
			"~> **Enabling any rule loads `ipfw` on the live firewall.** The first enabled rule loads the `ipfw` kernel module and reloads the firewall rules.\n\n" +
			"~> **Delete order follows references.** Refer to the target as `opnsense_trafficshaper_pipe.<name>.id` or `opnsense_trafficshaper_queue.<name>.id`: rules are then deleted before queues, and queues before pipes. A pipe or queue that a rule refers to cannot be deleted.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the rule back and fails when OPNsense returned different values for the mapped fields. Only the field names are reported.\n\n" +
			"Rules are matched in `sequence` order. Source and destination take networks, not aliases; use the `shaper` fields of the firewall filter rule for aliases. " +
			"Attributes with a default in core carry the same static default here; the provider sends every attribute. An import of a rule created outside Terraform therefore plans changes for defaulted attributes that differ.",

		Attributes: map[string]schema.Attribute{
			"enabled": boolDefault("Whether the rule is enabled.", true), // XML line 217
			"sequence": schema.Int64Attribute{
				MarkdownDescription: "Position of the rule, 1 to 1000000; lower values are matched first.", // lines 218-225
				Required:            true,
				Validators:          []validator.Int64{int64validator.Between(1, 1000000)},
			},
			"interface": schema.StringAttribute{
				MarkdownDescription: "Interface the rule applies to, such as `wan` or `lan`. Core defaults to `wan`; the provider requires it so that every rule names its path.", // line 229
				Required:            true,
			},
			"proto":           optionDefault("Protocol to match.", "ip", protoValues...), // line 243
			"source":          networkSetAttr("Source networks."),
			"source_not":      boolDefault("Invert the source match.", false), // line 271
			"src_port":        portAttr("Source port."),
			"destination":     networkSetAttr("Destination networks."),
			"destination_not": boolDefault("Invert the destination match.", false), // line 286
			"dst_port":        portAttr("Destination port."),
			"direction": schema.StringAttribute{
				MarkdownDescription: "Direction of the traffic: `in`, `out`, or `\"\"` for both.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""), // lines 321-327 declare no <Default>: both directions
				Validators:          []validator.String{stringvalidator.OneOf(directionValues...)},
			},
			"target": schema.StringAttribute{
				MarkdownDescription: "UUID of the pipe or queue that serves the traffic.",
				Required:            true,
				Validators:          []validator.String{uuidValue{}},
			},
			"description": schema.StringAttribute{MarkdownDescription: "Description for your reference.", Required: true},
			"id":          idAttr("rule"),
		},
	}
}

func convertRuleSchemaToStruct(d *ruleResourceModel) *trafficshaper.Rule {
	return &trafficshaper.Rule{
		Enabled:        tools.BoolToString(d.Enabled.ValueBool()),
		Sequence:       intToString(d.Sequence),
		Interface:      api.SelectedMap(d.Interface.ValueString()),
		Proto:          api.SelectedMap(d.Proto.ValueString()),
		Source:         tools.SetToStringSlice(d.Source),
		SourceNot:      tools.BoolToString(d.SourceNot.ValueBool()),
		SrcPort:        d.SrcPort.ValueString(),
		Destination:    tools.SetToStringSlice(d.Destination),
		DestinationNot: tools.BoolToString(d.DestinationNot.ValueBool()),
		DstPort:        d.DstPort.ValueString(),
		Direction:      api.SelectedMap(d.Direction.ValueString()),
		Target:         api.SelectedMap(d.Target.ValueString()),
		Description:    d.Description.ValueString(),
	}
}

func convertRuleStructToSchema(d *trafficshaper.Rule, id string) *ruleResourceModel {
	return &ruleResourceModel{
		Enabled:        types.BoolValue(tools.StringToBool(d.Enabled)),
		Sequence:       tools.StringToInt64Null(d.Sequence),
		Interface:      types.StringValue(d.Interface.String()),
		Proto:          types.StringValue(d.Proto.String()),
		Source:         tools.StringSliceToSet(d.Source),
		SourceNot:      types.BoolValue(tools.StringToBool(d.SourceNot)),
		SrcPort:        types.StringValue(d.SrcPort),
		Destination:    tools.StringSliceToSet(d.Destination),
		DestinationNot: types.BoolValue(tools.StringToBool(d.DestinationNot)),
		DstPort:        types.StringValue(d.DstPort),
		Direction:      types.StringValue(d.Direction.String()),
		Target:         types.StringValue(d.Target.String()),
		Description:    types.StringValue(d.Description),
		Id:             types.StringValue(id),
	}
}
