package routing

import (
	"context"
	"fmt"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var pathName = path.Root("name")

var _ datasource.DataSource = &gatewayGroupDataSource{}
var _ datasource.DataSourceWithConfigure = &gatewayGroupDataSource{}

func newGatewayGroupDataSource() datasource.DataSource {
	return &gatewayGroupDataSource{}
}

type gatewayGroupDataSource struct {
	client opnsense.Client
}

func (d *gatewayGroupDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_routing_gateway_group"
}

func (d *gatewayGroupDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = lookupSchema("Looks up a routing gateway group by name, so a renamed or missing group fails at plan time. "+
		"It returns every attribute of the `opnsense_routing_gateway_group` resource.",
		gatewayGroupResourceSchema())
}

func (d *gatewayGroupDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *gatewayGroupDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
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

func (d *gatewayGroupDataSource) lookup(ctx context.Context, name string) (*gatewayGroupResourceModel, error) {
	rows, err := d.client.Routing().GatewayGroupSearch(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to search gateway groups, got error: %w", err)
	}
	var matches, found int
	for i, row := range rows.Rows {
		if row.Name == name {
			matches++
			found = i
		}
	}
	switch matches {
	case 0:
		return nil, fmt.Errorf("no gateway group named %q", name)
	case 1:
	default:
		return nil, fmt.Errorf("%d gateway groups named %q, expected one", matches, name)
	}

	model, err := readGatewayGroup(ctx, d.client, &rows.Rows[found])
	if err != nil {
		return nil, fmt.Errorf("unable to read gateway group %q, got error: %w", name, err)
	}
	return model, nil
}
