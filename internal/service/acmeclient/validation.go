package acmeclient

import (
	"context"

	"github.com/browningluke/opnsense-go/pkg/acmeclient"
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &validationResource{}
var _ resource.ResourceWithConfigure = &validationResource{}
var _ resource.ResourceWithImportState = &validationResource{}

// validationResource defines the resource implementation.
type validationResource struct {
	*crud[acmeclient.Validation, validationResourceModel]
}

func newValidationResource() resource.Resource {
	return &validationResource{&crud[acmeclient.Validation, validationResourceModel]{
		kind: "validation",
		add: func(ctx context.Context, c *acmeclient.Controller, s *acmeclient.Validation) (string, error) {
			return c.AddValidation(ctx, s)
		},
		get: func(ctx context.Context, c *acmeclient.Controller, id string) (*acmeclient.Validation, error) {
			return c.GetValidation(ctx, id)
		},
		update: func(ctx context.Context, c *acmeclient.Controller, id string, s *acmeclient.Validation) error {
			return c.UpdateValidation(ctx, id, s)
		},
		del: func(ctx context.Context, c *acmeclient.Controller, id string) error {
			return c.DeleteValidation(ctx, id)
		},
		toStruct: convertValidationSchemaToStruct,
		toModel:  convertValidationStructToSchema,
	}}
}

func (r *validationResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_acmeclient_validation"
}

func (r *validationResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = validationResourceSchema()
}

// validationResourceModel describes the resource data model: the HTTP-01 flow
// through the OPNsense web service. The DNS-01, TLS-ALPN-01 and HAProxy fields
// of core are not mapped.
type validationResourceModel struct {
	Enabled              types.Bool   `tfsdk:"enabled"`
	Name                 types.String `tfsdk:"name"`
	Description          types.String `tfsdk:"description"`
	Method               types.String `tfsdk:"method"`
	HTTPService          types.String `tfsdk:"http_service"`
	HTTPOpnAutodiscovery types.Bool   `tfsdk:"http_opn_autodiscovery"`
	HTTPOpnInterface     types.String `tfsdk:"http_opn_interface"`
	HTTPOpnIPAddresses   types.Set    `tfsdk:"http_opn_ipaddresses"`

	Id types.String `tfsdk:"id"`
}

func validationResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "ACME client (os-acme-client) validation methods, limited to HTTP-01 through the OPNsense web service. " +
			"The DNS-API, TLS-ALPN-01 and HAProxy fields of the plugin are not part of this resource, and the provider never sends them, so an object that uses them keeps those values.\n\n" +
			"Import takes the UUID of the validation.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the validation back and fails when OPNsense returned different values for the mapped fields.",

		Attributes: map[string]schema.Attribute{
			"enabled":      enabledAttr("validation"),
			"name":         reqString("Validation name, 1 to 255 characters."),
			"description":  optString("Description for your reference, 1 to 255 characters."),
			"method":       reqString("Challenge type: `http01`, `dns01` or `tlsalpn01`. Only the HTTP-01 fields are mapped."),
			"http_service": reqString("HTTP-01 service: `opnsense` (OPNsense web service with an automatic port forward) or `haproxy`."),
			"http_opn_autodiscovery": schema.BoolAttribute{
				MarkdownDescription: "Discover the listen addresses of the OPNsense web service automatically. Core's own default is `true`.",
				Required:            true,
			},
			"http_opn_interface":   optString("Logical identifier of the interface to serve the challenge on, e.g. `wan`; used when `http_opn_autodiscovery` is off."),
			"http_opn_ipaddresses": optSet("IP addresses to serve the challenge on; used when `http_opn_autodiscovery` is off."),
			"id":                   idAttr("validation"),
		},
	}
}

func convertValidationSchemaToStruct(d *validationResourceModel) *acmeclient.Validation {
	return &acmeclient.Validation{
		Enabled:              tools.BoolToString(d.Enabled.ValueBool()),
		Name:                 d.Name.ValueString(),
		Description:          d.Description.ValueString(),
		Method:               api.SelectedMap(d.Method.ValueString()),
		HTTPService:          api.SelectedMap(d.HTTPService.ValueString()),
		HTTPOpnAutodiscovery: tools.BoolToString(d.HTTPOpnAutodiscovery.ValueBool()),
		HTTPOpnInterface:     api.SelectedMap(d.HTTPOpnInterface.ValueString()),
		HTTPOpnIPAddresses:   api.SelectedMapList(tools.SetToStringSlice(d.HTTPOpnIPAddresses)),
	}
}

func convertValidationStructToSchema(d *acmeclient.Validation, id string) *validationResourceModel {
	return &validationResourceModel{
		Enabled:              types.BoolValue(tools.StringToBool(d.Enabled)),
		Name:                 types.StringValue(d.Name),
		Description:          types.StringValue(d.Description),
		Method:               types.StringValue(d.Method.String()),
		HTTPService:          types.StringValue(d.HTTPService.String()),
		HTTPOpnAutodiscovery: types.BoolValue(tools.StringToBool(d.HTTPOpnAutodiscovery)),
		HTTPOpnInterface:     types.StringValue(d.HTTPOpnInterface.String()),
		HTTPOpnIPAddresses:   tools.StringSliceToSet(d.HTTPOpnIPAddresses),
		Id:                   types.StringValue(id),
	}
}
