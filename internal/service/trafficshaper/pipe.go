package trafficshaper

import (
	"context"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/trafficshaper"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &pipeResource{}
var _ resource.ResourceWithConfigure = &pipeResource{}
var _ resource.ResourceWithImportState = &pipeResource{}

// pipeResource defines the resource implementation.
type pipeResource struct {
	*crud[trafficshaper.Pipe, pipeResourceModel]
}

func newPipeResource() resource.Resource {
	return &pipeResource{&crud[trafficshaper.Pipe, pipeResourceModel]{
		kind: "pipe",
		add: func(ctx context.Context, c *trafficshaper.Controller, s *trafficshaper.Pipe) (string, error) {
			return c.AddPipe(ctx, s)
		},
		get: func(ctx context.Context, c *trafficshaper.Controller, id string) (*trafficshaper.Pipe, error) {
			return c.GetPipe(ctx, id)
		},
		update: func(ctx context.Context, c *trafficshaper.Controller, id string, s *trafficshaper.Pipe) error {
			return c.UpdatePipe(ctx, id, s)
		},
		del: func(ctx context.Context, c *trafficshaper.Controller, id string) error {
			return c.DeletePipe(ctx, id)
		},
		toStruct: convertPipeSchemaToStruct,
		toModel:  convertPipeStructToSchema,
	}}
}

func (r *pipeResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trafficshaper_pipe"
}

func (r *pipeResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = pipeResourceSchema()
}

// pipeResourceModel describes the resource data model. The origin of core is not mapped.
type pipeResourceModel struct {
	Number          types.Int64  `tfsdk:"number"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	Bandwidth       types.Int64  `tfsdk:"bandwidth"`
	BandwidthMetric types.String `tfsdk:"bandwidth_metric"`
	Queue           types.Int64  `tfsdk:"queue"`
	Mask            types.String `tfsdk:"mask"`
	Buckets         types.Int64  `tfsdk:"buckets"`
	Scheduler       types.String `tfsdk:"scheduler"`
	CodelEnable     types.Bool   `tfsdk:"codel_enable"`
	CodelTarget     types.Int64  `tfsdk:"codel_target"`
	CodelInterval   types.Int64  `tfsdk:"codel_interval"`
	CodelEcnEnable  types.Bool   `tfsdk:"codel_ecn_enable"`
	PieEnable       types.Bool   `tfsdk:"pie_enable"`
	FqcodelQuantum  types.Int64  `tfsdk:"fqcodel_quantum"`
	FqcodelLimit    types.Int64  `tfsdk:"fqcodel_limit"`
	FqcodelFlows    types.Int64  `tfsdk:"fqcodel_flows"`
	Delay           types.Int64  `tfsdk:"delay"`
	Description     types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

// Option values of core's TrafficShaper.xml (stable/26.7), pipes.pipe.
var (
	bandwidthMetricValues = []string{"bit", "Kbit", "Mbit", "Gbit"}                    // lines 26-31
	maskValues            = []string{"none", "src-ip", "dst-ip", "src-ip6", "dst-ip6"} // lines 42-48
	schedulerValues       = []string{"", "fifo", "rr", "qfq", "fq_codel", "fq_pie"}    // lines 56-63; "" is Weighted Fair Queueing
)

func pipeResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Traffic shaper pipes of OPNsense core (dummynet, `dnctl`). Import takes the UUID of the pipe.\n\n" +
			"~> **Enabling the first object loads the shaper on the live firewall.** While every pipe and queue is disabled or absent, the reconfigure is a no-op for live traffic. " +
			"The first enabled pipe or queue loads the `dnctl` and `ipfw` kernel modules and reloads the firewall rules (plan it separately, see homelab-infra#1531).\n\n" +
			"~> **Delete order follows references.** A pipe that a queue refers to cannot be deleted. Refer to `opnsense_trafficshaper_pipe.<name>.id` from the queue so the queue is deleted first.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the pipe back and fails when OPNsense returned different values for the mapped fields. Only the field names are reported.\n\n" +
			"-> **Shaper rules are not provided.** Assign traffic to a pipe or queue with `shaper` and `reverse_shaper` of the firewall filter rule, which also takes aliases.\n\n" +
			"Attributes with a default in core carry the same static default here; the provider sends every attribute. An import of a pipe created outside Terraform therefore plans changes for defaulted attributes that differ.",

		Attributes: map[string]schema.Attribute{
			"number":           numberAttr("pipe"),
			"enabled":          boolDefault("Whether the pipe is enabled.", true),                                                                       // XML line 15
			"bandwidth":        schema.Int64Attribute{MarkdownDescription: "Bandwidth of the pipe, at least 1, in `bandwidth_metric`.", Required: true}, // line 18
			"bandwidth_metric": optionDefault("Unit of `bandwidth`.", "Kbit", bandwidthMetricValues...),                                                 // line 25
			"queue":            optInt("Queue size in slots, 2 to 100."),
			"mask":             optionDefault("Dynamic pipe mask: one pipe per source or destination address.", "none", maskValues...), // line 41
			"buckets":          optInt("Size of the hash table for dynamic pipes, 1 to 65535."),
			"scheduler": schema.StringAttribute{
				MarkdownDescription: "Scheduler. One of `fifo`, `rr` (Deficit Round Robin), `qfq`, `fq_codel`, `fq_pie`; `\"\"` is Weighted Fair Queueing. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:          []validator.String{stringvalidator.OneOf(schedulerValues...)},
			},
			"codel_enable":     boolDefault("Enable CoDel. Cannot be combined with `pie_enable`.", false), // line 66
			"codel_target":     optInt("CoDel target delay in ms, 1 to 10000."),
			"codel_interval":   optInt("CoDel interval in ms, 1 to 10000."),
			"codel_ecn_enable": boolDefault("Enable ECN for CoDel.", false),                               // line 87
			"pie_enable":       boolDefault("Enable PIE. Cannot be combined with `codel_enable`.", false), // line 91
			"fqcodel_quantum":  optInt("FlowQueue-CoDel quantum, 1 to 65535."),
			"fqcodel_limit":    optInt("FlowQueue-CoDel limit, 1 to 65535."),
			"fqcodel_flows":    optInt("FlowQueue-CoDel flows, 1 to 65535."),
			"delay":            optInt("Delay in ms, 1 to 3000."),
			"description":      schema.StringAttribute{MarkdownDescription: "Description for your reference.", Required: true}, // line 121
			"id":               idAttr("pipe"),
		},
	}
}

func convertPipeSchemaToStruct(d *pipeResourceModel) *trafficshaper.Pipe {
	return &trafficshaper.Pipe{
		Number:          intToString(d.Number),
		Enabled:         tools.BoolToString(d.Enabled.ValueBool()),
		Bandwidth:       intToString(d.Bandwidth),
		BandwidthMetric: api.SelectedMap(d.BandwidthMetric.ValueString()),
		Queue:           intToString(d.Queue),
		Mask:            api.SelectedMap(d.Mask.ValueString()),
		Buckets:         intToString(d.Buckets),
		Scheduler:       api.SelectedMap(d.Scheduler.ValueString()),
		CodelEnable:     tools.BoolToString(d.CodelEnable.ValueBool()),
		CodelTarget:     intToString(d.CodelTarget),
		CodelInterval:   intToString(d.CodelInterval),
		CodelEcnEnable:  tools.BoolToString(d.CodelEcnEnable.ValueBool()),
		PieEnable:       tools.BoolToString(d.PieEnable.ValueBool()),
		FqcodelQuantum:  intToString(d.FqcodelQuantum),
		FqcodelLimit:    intToString(d.FqcodelLimit),
		FqcodelFlows:    intToString(d.FqcodelFlows),
		Delay:           intToString(d.Delay),
		Description:     d.Description.ValueString(),
	}
}

func convertPipeStructToSchema(d *trafficshaper.Pipe, id string) *pipeResourceModel {
	return &pipeResourceModel{
		Number:          tools.StringToInt64Null(d.Number),
		Enabled:         types.BoolValue(tools.StringToBool(d.Enabled)),
		Bandwidth:       tools.StringToInt64Null(d.Bandwidth),
		BandwidthMetric: types.StringValue(d.BandwidthMetric.String()),
		Queue:           tools.StringToInt64Null(d.Queue),
		Mask:            types.StringValue(d.Mask.String()),
		Buckets:         tools.StringToInt64Null(d.Buckets),
		Scheduler:       types.StringValue(d.Scheduler.String()),
		CodelEnable:     types.BoolValue(tools.StringToBool(d.CodelEnable)),
		CodelTarget:     tools.StringToInt64Null(d.CodelTarget),
		CodelInterval:   tools.StringToInt64Null(d.CodelInterval),
		CodelEcnEnable:  types.BoolValue(tools.StringToBool(d.CodelEcnEnable)),
		PieEnable:       types.BoolValue(tools.StringToBool(d.PieEnable)),
		FqcodelQuantum:  tools.StringToInt64Null(d.FqcodelQuantum),
		FqcodelLimit:    tools.StringToInt64Null(d.FqcodelLimit),
		FqcodelFlows:    tools.StringToInt64Null(d.FqcodelFlows),
		Delay:           tools.StringToInt64Null(d.Delay),
		Description:     types.StringValue(d.Description),
		Id:              types.StringValue(id),
	}
}
