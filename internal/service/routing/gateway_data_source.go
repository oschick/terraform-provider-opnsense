package routing

import (
	"context"
	"fmt"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSource = &gatewayDataSource{}
var _ datasource.DataSourceWithConfigure = &gatewayDataSource{}

func newGatewayDataSource() datasource.DataSource {
	return &gatewayDataSource{}
}

type gatewayDataSource struct {
	client opnsense.Client
}

func (d *gatewayDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_routing_gateway"
}

func (d *gatewayDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = lookupSchema("Looks up a routing gateway by name, so a renamed or missing gateway fails at plan time. "+
		"Stored gateways return every attribute of the `opnsense_routing_gateway` resource. "+
		"Dynamic gateways that core derives (`Null4`, `Null6`, and the interface gateways such as `WAN_DHCP` or `WAN_SLAAC`) "+
		"are found too, but have no UUID: `id` is null, and only `name`, `description`, `interface`, `ipprotocol`, `gateway` and `disabled` are set (the rest is null).",
		gatewayResourceSchema())
}

func (d *gatewayDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	apiClient, ok := req.ProviderData.(*api.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *api.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	d.client = opnsense.NewClient(apiClient)
}

func (d *gatewayDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, pathName, &name)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := d.lookup(ctx, name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (d *gatewayDataSource) lookup(ctx context.Context, name string) (*gatewayResourceModel, error) {
	rows, err := d.client.Routing().GatewaySearch(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to search gateways, got error: %w", err)
	}
	var matches int
	var found int
	for i, row := range rows.Rows {
		if row.Name == name {
			matches++
			found = i
		}
	}
	switch matches {
	case 0:
		return nil, fmt.Errorf("no gateway named %q", name)
	case 1:
	default:
		return nil, fmt.Errorf("%d gateways named %q, expected one", matches, name)
	}
	row := rows.Rows[found]

	// Core lists a dynamic gateway with its name as uuid: it isn't stored, so
	// the row is all there is.
	if !tools.IsUUID(row.Id) {
		return &gatewayResourceModel{
			Name:        types.StringValue(row.Name),
			Description: types.StringValue(row.Description),
			Disabled:    types.BoolValue(row.Disabled),
			Interface:   types.StringValue(row.Interface),
			IPProtocol:  types.StringValue(row.IPProtocol),
			Gateway:     types.StringValue(row.Gateway),
		}, nil
	}

	live, err := d.client.Routing().GetGateway(ctx, row.Id)
	if err != nil {
		return nil, fmt.Errorf("unable to read gateway %q, got error: %w", name, err)
	}
	model := convertGatewayStructToSchema(live)
	model.Id = types.StringValue(row.Id)
	return model, nil
}
