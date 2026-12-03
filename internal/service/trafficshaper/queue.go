package trafficshaper

import (
	"context"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/trafficshaper"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &queueResource{}
var _ resource.ResourceWithConfigure = &queueResource{}
var _ resource.ResourceWithImportState = &queueResource{}

// queueResource defines the resource implementation.
type queueResource struct {
	*crud[trafficshaper.Queue, queueResourceModel]
}

func newQueueResource() resource.Resource {
	return &queueResource{&crud[trafficshaper.Queue, queueResourceModel]{
		kind: "queue",
		add: func(ctx context.Context, c *trafficshaper.Controller, s *trafficshaper.Queue) (string, error) {
			return c.AddQueue(ctx, s)
		},
		get: func(ctx context.Context, c *trafficshaper.Controller, id string) (*trafficshaper.Queue, error) {
			return c.GetQueue(ctx, id)
		},
		update: func(ctx context.Context, c *trafficshaper.Controller, id string, s *trafficshaper.Queue) error {
			return c.UpdateQueue(ctx, id, s)
		},
		del: func(ctx context.Context, c *trafficshaper.Controller, id string) error {
			return c.DeleteQueue(ctx, id)
		},
		toStruct: convertQueueSchemaToStruct,
		toModel:  convertQueueStructToSchema,
	}}
}

func (r *queueResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trafficshaper_queue"
}

func (r *queueResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = queueResourceSchema()
}

// queueResourceModel describes the resource data model. The origin of core is not mapped.
type queueResourceModel struct {
	Number         types.Int64  `tfsdk:"number"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	Pipe           types.String `tfsdk:"pipe"`
	Weight         types.Int64  `tfsdk:"weight"`
	Mask           types.String `tfsdk:"mask"`
	Buckets        types.Int64  `tfsdk:"buckets"`
	CodelEnable    types.Bool   `tfsdk:"codel_enable"`
	CodelTarget    types.Int64  `tfsdk:"codel_target"`
	CodelInterval  types.Int64  `tfsdk:"codel_interval"`
	CodelEcnEnable types.Bool   `tfsdk:"codel_ecn_enable"`
	PieEnable      types.Bool   `tfsdk:"pie_enable"`
	Description    types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

// uuidValue accepts only the UUID of a pipe: core's relation field takes the UUID.
type uuidValue struct{}

func (uuidValue) Description(context.Context) string { return "value must be a UUID" }

func (v uuidValue) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (uuidValue) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !tools.IsUUID(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid pipe", "Expected the UUID of a traffic shaper pipe, such as opnsense_trafficshaper_pipe.<name>.id.")
	}
}

func queueResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Traffic shaper queues of OPNsense core (dummynet, `dnctl`), each served by a pipe. Import takes the UUID of the queue.\n\n" +
			"~> **Enabling the first object loads the shaper on the live firewall.** While every pipe and queue is disabled or absent, the reconfigure is a no-op for live traffic. " +
			"The first enabled pipe or queue loads the `dnctl` and `ipfw` kernel modules and reloads the firewall rules (plan it separately, see homelab-infra#1531).\n\n" +
			"~> **Delete order follows references.** Refer to the pipe as `opnsense_trafficshaper_pipe.<name>.id`: the queue is then deleted before its pipe, and a pipe that a queue refers to cannot be deleted.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the queue back and fails when OPNsense returned different values for the mapped fields. Only the field names are reported.\n\n" +
			"-> **Shaper rules are not provided.** Assign traffic to a pipe or queue with `shaper` and `reverse_shaper` of the firewall filter rule, which also takes aliases.\n\n" +
			"Attributes with a default in core carry the same static default here; the provider sends every attribute. An import of a queue created outside Terraform therefore plans changes for defaulted attributes that differ.",

		Attributes: map[string]schema.Attribute{
			"number":  numberAttr("queue"),
			"enabled": boolDefault("Whether the queue is enabled.", true), // XML line 134
			"pipe": schema.StringAttribute{
				MarkdownDescription: "UUID of the pipe that serves the queue.", // line 137
				Required:            true,
				Validators:          []validator.String{uuidValue{}},
			},
			"weight": schema.Int64Attribute{
				MarkdownDescription: "Weight of the queue within its pipe, 1 to 100. Core's default is `100`.", // line 148
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(100),
			},
			"mask":             optionDefault("Dynamic queue mask: one queue per source or destination address.", "none", maskValues...), // line 155
			"buckets":          optInt("Size of the hash table for dynamic queues, 1 to 65535."),
			"codel_enable":     boolDefault("Enable CoDel. Cannot be combined with `pie_enable`.", false), // line 172
			"codel_target":     optInt("CoDel target delay in ms, 1 to 10000."),
			"codel_interval":   optInt("CoDel interval in ms, 1 to 10000."),
			"codel_ecn_enable": boolDefault("Enable ECN for CoDel.", false),                                                    // line 193
			"pie_enable":       boolDefault("Enable PIE. Cannot be combined with `codel_enable`.", false),                      // line 197
			"description":      schema.StringAttribute{MarkdownDescription: "Description for your reference.", Required: true}, // line 206
			"id":               idAttr("queue"),
		},
	}
}

func convertQueueSchemaToStruct(d *queueResourceModel) *trafficshaper.Queue {
	return &trafficshaper.Queue{
		Number:         intToString(d.Number),
		Enabled:        tools.BoolToString(d.Enabled.ValueBool()),
		Pipe:           api.SelectedMap(d.Pipe.ValueString()),
		Weight:         intToString(d.Weight),
		Mask:           api.SelectedMap(d.Mask.ValueString()),
		Buckets:        intToString(d.Buckets),
		CodelEnable:    tools.BoolToString(d.CodelEnable.ValueBool()),
		CodelTarget:    intToString(d.CodelTarget),
		CodelInterval:  intToString(d.CodelInterval),
		CodelEcnEnable: tools.BoolToString(d.CodelEcnEnable.ValueBool()),
		PieEnable:      tools.BoolToString(d.PieEnable.ValueBool()),
		Description:    d.Description.ValueString(),
	}
}

func convertQueueStructToSchema(d *trafficshaper.Queue, id string) *queueResourceModel {
	return &queueResourceModel{
		Number:         tools.StringToInt64Null(d.Number),
		Enabled:        types.BoolValue(tools.StringToBool(d.Enabled)),
		Pipe:           types.StringValue(d.Pipe.String()),
		Weight:         tools.StringToInt64Null(d.Weight),
		Mask:           types.StringValue(d.Mask.String()),
		Buckets:        tools.StringToInt64Null(d.Buckets),
		CodelEnable:    types.BoolValue(tools.StringToBool(d.CodelEnable)),
		CodelTarget:    tools.StringToInt64Null(d.CodelTarget),
		CodelInterval:  tools.StringToInt64Null(d.CodelInterval),
		CodelEcnEnable: types.BoolValue(tools.StringToBool(d.CodelEcnEnable)),
		PieEnable:      types.BoolValue(tools.StringToBool(d.PieEnable)),
		Description:    types.StringValue(d.Description),
		Id:             types.StringValue(id),
	}
}
