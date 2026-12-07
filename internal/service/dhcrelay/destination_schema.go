package dhcrelay

import (
	"context"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/dhcrelay"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// destinationResourceModel describes the resource data model.
type destinationResourceModel struct {
	Name    types.String `tfsdk:"name"`
	Servers types.Set    `tfsdk:"servers"`

	Id types.String `tfsdk:"id"`
}

func destinationResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "DHCP relay destinations: the DHCP servers that relays forward to. " +
			"Import takes the UUID of the destination (the `uuid` of `/api/dhcrelay/settings/searchDest` entries). " +
			"A destination that a relay references can't be deleted.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the destination. It must be unique.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"servers": schema.SetAttribute{
				MarkdownDescription: "IP addresses of the DHCP servers. All addresses must be of one family, IPv4 or IPv6. The order does not matter.",
				Required:            true,
				ElementType:         types.StringType,
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1)},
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

func convertDestinationSchemaToStruct(ctx context.Context, d *destinationResourceModel) (*dhcrelay.Destination, diag.Diagnostics) {
	var servers []string
	diags := d.Servers.ElementsAs(ctx, &servers, false)

	return &dhcrelay.Destination{
		Name:    d.Name.ValueString(),
		Servers: api.SelectedMapList(servers),
	}, diags
}

func convertDestinationStructToSchema(d *dhcrelay.Destination) (*destinationResourceModel, diag.Diagnostics) {
	return &destinationResourceModel{
		Name: types.StringValue(d.Name),
		// An empty list comes back as one empty key; the helper skips it.
		Servers: tools.StringSliceToSet(d.Servers),
	}, nil
}
