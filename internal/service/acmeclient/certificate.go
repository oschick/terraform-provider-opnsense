package acmeclient

import (
	"context"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/acmeclient"
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &certificateResource{}
var _ resource.ResourceWithConfigure = &certificateResource{}
var _ resource.ResourceWithImportState = &certificateResource{}
var _ resource.ResourceWithValidateConfig = &certificateResource{}

// certificateResource defines the resource implementation.
type certificateResource struct {
	*crud[acmeclient.Certificate, certificateResourceModel]
}

func newCertificateResource() resource.Resource {
	return &certificateResource{&crud[acmeclient.Certificate, certificateResourceModel]{
		kind: "certificate",
		add: func(ctx context.Context, c *acmeclient.Controller, s *acmeclient.Certificate) (string, error) {
			return c.AddCertificate(ctx, s)
		},
		get: func(ctx context.Context, c *acmeclient.Controller, id string) (*acmeclient.Certificate, error) {
			return c.GetCertificate(ctx, id)
		},
		update: func(ctx context.Context, c *acmeclient.Controller, id string, s *acmeclient.Certificate) error {
			return c.UpdateCertificate(ctx, id, s)
		},
		del: func(ctx context.Context, c *acmeclient.Controller, id string) error {
			return c.DeleteCertificate(ctx, id)
		},
		toStruct: convertCertificateSchemaToStruct,
		toModel:  convertCertificateStructToSchema,
	}}
}

func (r *certificateResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_acmeclient_certificate"
}

func (r *certificateResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = certificateResourceSchema()
}

// certificateResourceModel describes the resource data model. certRefId,
// lastUpdate, statusCode and statusLastUpdate of core are derived and not mapped.
type certificateResourceModel struct {
	Enabled          types.Bool   `tfsdk:"enabled"`
	Name             types.String `tfsdk:"name"`
	Description      types.String `tfsdk:"description"`
	AltNames         types.Set    `tfsdk:"alt_names"`
	Account          types.String `tfsdk:"account"`
	ValidationMethod types.String `tfsdk:"validation_method"`
	RestartActions   types.Set    `tfsdk:"restart_actions"`
	KeyLength        types.String `tfsdk:"key_length"`
	AutoRenewal      types.Bool   `tfsdk:"auto_renewal"`
	RenewInterval    types.Int64  `tfsdk:"renew_interval"`

	Id types.String `tfsdk:"id"`
}

func certificateResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "ACME client (os-acme-client) certificates. This resource manages the configuration only. " +
			"**Saving never issues a certificate:** issuance, renewal and the restart actions stay with the plugin's own cron job and its automation. " +
			"The provider never signs, revokes or runs automation, and the certificate reference, last update and status fields are not part of this resource.\n\n" +
			"Import takes the UUID of the certificate.\n\n" +
			"~> **Deleting runs `remove-cert`.** Before the object is removed, OPNsense runs `acmeclient remove-cert`, which wipes the acme.sh state of the certificate, so a destroy and re-create loses it and the next issuance starts from scratch. " +
			"No attribute forces a replace. Use `lifecycle { prevent_destroy = true }` on the live certificate.\n\n" +
			"~> **Changes apply at the next renewal.** A changed `alt_names` or `key_length` takes effect only at the next renewal or a manual sign in the plugin; the provider does not trigger one.\n\n" +
			"~> **Restart action order.** Core runs restart actions in order, but the provider reads and sends them sorted by UUID, so the order is not kept.\n\n" +
			"~> **Relations accept only enabled targets.** `account`, `validation_method` and `restart_actions` must reference enabled objects, otherwise OPNsense rejects the write.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the certificate back and fails when OPNsense returned different values for the mapped fields.",

		Attributes: map[string]schema.Attribute{
			"enabled":           enabledAttr("certificate"),
			"name":              reqString("Common name of the certificate, a FQDN."),
			"description":       optString("Description for your reference, 1 to 255 characters."),
			"alt_names":         optSet("Alternative names (SANs). Must be lowercase: core lowercases them, so a mixed-case value would show as a diff."),
			"account":           reqString("UUID of the ACME account (`opnsense_acmeclient_account`)."),
			"validation_method": reqString("UUID of the validation method (`opnsense_acmeclient_validation`)."),
			"restart_actions":   optSet("UUIDs of the automation actions (`opnsense_acmeclient_action`) to run after issuance."),
			"key_length":        reqString("Key type: `key_2048`, `key_3072`, `key_4096`, `key_ec256` or `key_ec384`. Applies at the next renewal."),
			"auto_renewal": schema.BoolAttribute{
				MarkdownDescription: "Renew the certificate automatically through the plugin's cron job. Core's own default is `true`.",
				Required:            true,
			},
			"renew_interval": schema.Int64Attribute{
				MarkdownDescription: "Renewal interval in days, 0 to 5000. Core's own default is 60.",
				Required:            true,
			},
			"id": idAttr("certificate"),
		},
	}
}

// ValidateConfig requires lowercase alt_names, which is what core stores.
func (r *certificateResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data certificateResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if data.AltNames.IsUnknown() || data.AltNames.IsNull() {
		return
	}
	for _, v := range data.AltNames.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsUnknown() || s.IsNull() {
			continue
		}
		if s.ValueString() != strings.ToLower(s.ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("alt_names"),
				"Alternative names must be lowercase",
				`Core lowercases "alt_names", so `+s.ValueString()+` would show as a diff on every plan. Use `+strings.ToLower(s.ValueString())+`.`)
		}
	}
}

func convertCertificateSchemaToStruct(d *certificateResourceModel) *acmeclient.Certificate {
	return &acmeclient.Certificate{
		Enabled:          tools.BoolToString(d.Enabled.ValueBool()),
		Name:             d.Name.ValueString(),
		Description:      d.Description.ValueString(),
		AltNames:         api.SelectedMapList(tools.SetToStringSlice(d.AltNames)),
		Account:          api.SelectedMap(d.Account.ValueString()),
		ValidationMethod: api.SelectedMap(d.ValidationMethod.ValueString()),
		RestartActions:   api.SelectedMapList(tools.SetToStringSlice(d.RestartActions)),
		KeyLength:        api.SelectedMap(d.KeyLength.ValueString()),
		AutoRenewal:      tools.BoolToString(d.AutoRenewal.ValueBool()),
		RenewInterval:    tools.Int64ToString(d.RenewInterval.ValueInt64()),
	}
}

func convertCertificateStructToSchema(d *acmeclient.Certificate, id string) *certificateResourceModel {
	return &certificateResourceModel{
		Enabled:          types.BoolValue(tools.StringToBool(d.Enabled)),
		Name:             types.StringValue(d.Name),
		Description:      types.StringValue(d.Description),
		AltNames:         tools.StringSliceToSet(d.AltNames),
		Account:          types.StringValue(d.Account.String()),
		ValidationMethod: types.StringValue(d.ValidationMethod.String()),
		RestartActions:   tools.StringSliceToSet(d.RestartActions),
		KeyLength:        types.StringValue(d.KeyLength.String()),
		AutoRenewal:      types.BoolValue(tools.StringToBool(d.AutoRenewal)),
		RenewInterval:    types.Int64Value(tools.StringToInt64(d.RenewInterval)),
		Id:               types.StringValue(id),
	}
}
