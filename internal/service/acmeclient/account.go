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

var _ resource.Resource = &accountResource{}
var _ resource.ResourceWithConfigure = &accountResource{}
var _ resource.ResourceWithImportState = &accountResource{}

// accountResource defines the resource implementation.
type accountResource struct {
	*crud[acmeclient.Account, accountResourceModel]
}

func newAccountResource() resource.Resource {
	return &accountResource{&crud[acmeclient.Account, accountResourceModel]{
		kind: "account",
		add: func(ctx context.Context, c *acmeclient.Controller, s *acmeclient.Account) (string, error) {
			return c.AddAccount(ctx, s)
		},
		get: func(ctx context.Context, c *acmeclient.Controller, id string) (*acmeclient.Account, error) {
			return c.GetAccount(ctx, id)
		},
		update: func(ctx context.Context, c *acmeclient.Controller, id string, s *acmeclient.Account) error {
			return c.UpdateAccount(ctx, id, s)
		},
		del: func(ctx context.Context, c *acmeclient.Controller, id string) error {
			return c.DeleteAccount(ctx, id)
		},
		toStruct: convertAccountSchemaToStruct,
		toModel:  convertAccountStructToSchema,
	}}
}

func (r *accountResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_acmeclient_account"
}

func (r *accountResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = accountResourceSchema()
}

// accountResourceModel describes the resource data model. The account private
// key, statusCode and statusLastUpdate of core are not mapped.
type accountResourceModel struct {
	Enabled     types.Bool   `tfsdk:"enabled"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Email       types.String `tfsdk:"email"`
	CA          types.String `tfsdk:"ca"`
	CustomCA    types.String `tfsdk:"custom_ca"`
	EabKid      types.String `tfsdk:"eab_kid"`
	EabHmac     types.String `tfsdk:"eab_hmac"`

	Id types.String `tfsdk:"id"`
}

func accountResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "ACME client (os-acme-client) accounts. Saving an account never registers it: registration is a separate action of the plugin, " +
			"and the account private key is created and kept by OPNsense. The key, the registration status and its timestamp are not part of this resource.\n\n" +
			"Import takes the UUID of the account.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the account back and fails when OPNsense returned different values for the mapped fields: " +
			"a wrong key can return `saved` without changing anything.\n\n" +
			"~> **EAB credentials.** `eab_kid` and `eab_hmac` are only needed to register an account at a CA that requires external account binding, and are spent once the account is registered. " +
			"`eab_hmac` is sensitive and kept in state; adopting a registered account does not need either.",

		Attributes: map[string]schema.Attribute{
			"enabled":     enabledAttr("account"),
			"name":        reqString("Account name, 1 to 255 characters."),
			"description": optString("Description for your reference, 1 to 255 characters."),
			"email":       optString("Contact e-mail address of the account."),
			"ca":          reqString("Certificate authority: `buypass`, `buypass_test`, `google`, `google_test`, `letsencrypt`, `letsencrypt_test`, `sslcom`, `zerossl` or `custom`."),
			"custom_ca":   optString("ACME directory URL for `ca = \"custom\"`, without a trailing slash."),
			"eab_kid":     optString("External account binding key ID."),
			"eab_hmac": func() schema.StringAttribute {
				a := optString("External account binding HMAC key.")
				a.Sensitive = true
				return a
			}(),
			"id": idAttr("account"),
		},
	}
}

func convertAccountSchemaToStruct(d *accountResourceModel) *acmeclient.Account {
	return &acmeclient.Account{
		Enabled:     tools.BoolToString(d.Enabled.ValueBool()),
		Name:        d.Name.ValueString(),
		Description: d.Description.ValueString(),
		Email:       d.Email.ValueString(),
		CA:          api.SelectedMap(d.CA.ValueString()),
		CustomCA:    d.CustomCA.ValueString(),
		EabKid:      d.EabKid.ValueString(),
		EabHmac:     d.EabHmac.ValueString(),
	}
}

func convertAccountStructToSchema(d *acmeclient.Account, id string) *accountResourceModel {
	return &accountResourceModel{
		Enabled:     types.BoolValue(tools.StringToBool(d.Enabled)),
		Name:        types.StringValue(d.Name),
		Description: types.StringValue(d.Description),
		Email:       types.StringValue(d.Email),
		CA:          types.StringValue(d.CA.String()),
		CustomCA:    types.StringValue(d.CustomCA),
		EabKid:      types.StringValue(d.EabKid),
		EabHmac:     types.StringValue(d.EabHmac),
		Id:          types.StringValue(id),
	}
}
