package routing

import (
	"context"
	"sort"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/routing"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// gatewayGroupResourceModel describes the resource data model.
type gatewayGroupResourceModel struct {
	Name        types.String `tfsdk:"name"`
	Members     types.Set    `tfsdk:"members"`
	Trigger     types.String `tfsdk:"trigger"`
	PoolOptions types.String `tfsdk:"pool_options"`
	Description types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

type gatewayGroupMember struct {
	Gateway types.String `tfsdk:"gateway"`
	Tier    types.Int64  `tfsdk:"tier"`
}

var gatewayGroupMemberTypes = map[string]attr.Type{
	"gateway": types.StringType,
	"tier":    types.Int64Type,
}

// Core keeps the tiers in the multi-select fields item, item2, ..., item5.
const gatewayGroupTiers = 5

func gatewayGroupResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Routing gateway groups: gateways ordered in tiers, for failover and load balancing. " +
			"Import takes the UUID of the group (the `uuid` of `/api/routing/group_settings/search` entries). " +
			"A group can't be renamed in place (core refuses), so changing `name` replaces it, and a group that a gateway-using object (for example a firewall rule or a DNS server) references can't be deleted.\n\n" +
			"Members reference gateways by name, so create the gateways first (reference `opnsense_routing_gateway.<name>.name` to order it). " +
			"Gateways of the same tier share the traffic; a higher tier is used only when no gateway of the lower tier is up. " +
			"Core requires at least one member.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Group name: 1 to 32 characters of `a-zA-Z0-9_-`, and not the name of a gateway. Changing it replaces the group.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"members": schema.SetNestedAttribute{
				MarkdownDescription: "Gateways in the group with their tier. The order does not matter. At least one member must be in tier 1 (core can't clear tier 1 once set), and a gateway can be in one tier only.",
				Required:            true,
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"gateway": schema.StringAttribute{
							MarkdownDescription: "Gateway name.",
							Required:            true,
							Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"tier": schema.Int64Attribute{
							MarkdownDescription: "Tier, 1 to 5; tier 1 is used first.",
							Required:            true,
							Validators:          []validator.Int64{int64validator.Between(1, gatewayGroupTiers)},
						},
					},
				},
			},
			"trigger": schema.StringAttribute{
				MarkdownDescription: "When a member counts as down: `down` (member down), `downloss` (packet loss), `downlatency` (high latency) or `downlosslatency` (packet loss or high latency). Defaults to `down`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("down"),
				Validators: []validator.String{
					stringvalidator.OneOf("down", "downloss", "downlatency", "downlosslatency"),
				},
			},
			"pool_options": schema.StringAttribute{
				MarkdownDescription: "Pool option for gateways of the same tier: empty (default), `round-robin` or `round-robin sticky-address`. Defaults to empty.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				Validators: []validator.String{
					stringvalidator.OneOf("", "round-robin", "round-robin sticky-address"),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description for your reference. Defaults to empty.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the group.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func convertGatewayGroupSchemaToStruct(ctx context.Context, d *gatewayGroupResourceModel) (*routing.GatewayGroup, diag.Diagnostics) {
	var members []gatewayGroupMember
	diags := d.Members.ElementsAs(ctx, &members, false)

	tiers := make([]api.SelectedMapList, gatewayGroupTiers)
	for i := range tiers {
		// An empty tier is sent as "", which clears it.
		tiers[i] = api.SelectedMapList{}
	}
	for _, m := range members {
		if t := m.Tier.ValueInt64(); t >= 1 && t <= gatewayGroupTiers {
			tiers[t-1] = append(tiers[t-1], m.Gateway.ValueString())
		}
	}

	return &routing.GatewayGroup{
		Name:        d.Name.ValueString(),
		Tier1:       tiers[0],
		Tier2:       tiers[1],
		Tier3:       tiers[2],
		Tier4:       tiers[3],
		Tier5:       tiers[4],
		Trigger:     api.SelectedMap(d.Trigger.ValueString()),
		PoolOptions: api.SelectedMap(d.PoolOptions.ValueString()),
		Description: d.Description.ValueString(),
	}, diags
}

func convertGatewayGroupStructToSchema(d *routing.GatewayGroup) (*gatewayGroupResourceModel, diag.Diagnostics) {
	var elems []attr.Value
	for i, tier := range []api.SelectedMapList{d.Tier1, d.Tier2, d.Tier3, d.Tier4, d.Tier5} {
		names := append([]string(nil), tier...)
		sort.Strings(names)
		for _, gw := range names {
			if gw == "" {
				continue
			}
			obj, diags := types.ObjectValue(gatewayGroupMemberTypes, map[string]attr.Value{
				"gateway": types.StringValue(gw),
				"tier":    types.Int64Value(int64(i + 1)),
			})
			if diags.HasError() {
				return nil, diags
			}
			elems = append(elems, obj)
		}
	}
	members, diags := types.SetValue(types.ObjectType{AttrTypes: gatewayGroupMemberTypes}, elems)
	if diags.HasError() {
		return nil, diags
	}

	return &gatewayGroupResourceModel{
		Name:        types.StringValue(d.Name),
		Members:     members,
		Trigger:     types.StringValue(d.Trigger.String()),
		PoolOptions: types.StringValue(d.PoolOptions.String()),
		Description: types.StringValue(d.Description),
	}, nil
}
