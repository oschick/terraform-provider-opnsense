package ipsec

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/ipsec"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// keyPairResourceModel describes the resource data model.
type keyPairResourceModel struct {
	Name        types.String `tfsdk:"name"`
	KeyType     types.String `tfsdk:"key_type"`
	PublicKey   pemValue     `tfsdk:"public_key"`
	PrivateKey  pemValue     `tfsdk:"private_key"`
	KeySize     types.Int64  `tfsdk:"key_size"`
	Fingerprint types.String `tfsdk:"fingerprint"`

	Id types.String `tfsdk:"id"`
}

func keyPairResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "IPsec key pairs, used by connections that authenticate with public keys (`pubkey`). " +
			"Import takes the UUID of the key pair (the `uuid` of `/api/ipsec/key_pairs/search_item` entries).\n\n" +
			"The private key is sensitive: it is stored in the Terraform state, so supply it from a secret store and keep the state protected. " +
			"It is optional: core also holds key pairs with only a peer's public key, for which the private key stays empty. " +
			"Core returns the private key on read, so a key changed outside Terraform shows as a diff. " +
			"Keys are compared after normalising line endings and the whitespace around each line, so a pasted or imported key plans no diff. " +
			"Core checks that the private key belongs to the public key and rejects the write when it does not.\n\n" +
			"Authentication entries (`public_keys` of `opnsense_ipsec_auth_local` and `opnsense_ipsec_auth_remote`) reference a key pair by its UUID, so reference it by `.id`, which lets Terraform detach it before deleting it. " +
			"Core does not refuse to delete a key pair that an entry still references: it unlinks the key pair's `{uuid}.pem` on the next reload and the tunnel fails.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the key pair.",
				Required:            true,
			},
			"key_type": schema.StringAttribute{
				MarkdownDescription: "Type of the key pair: `rsa` or `ecdsa`.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("rsa", "ecdsa"),
				},
			},
			"public_key": schema.StringAttribute{
				CustomType:          pemType{},
				MarkdownDescription: "Public key in X.509 (PEM) format, including the `-----BEGIN ...-----` and `-----END ...-----` lines. Required.",
				// Optional and computed only so the plan can keep the stored text when the
				// configured one differs in whitespace; ValidateConfig requires it.
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{pemSemanticPlan{}},
			},
			"private_key": schema.StringAttribute{
				CustomType:          pemType{},
				MarkdownDescription: "Private key in PEM format that belongs to `public_key`, including the `-----BEGIN ...-----` and `-----END ...-----` lines. Sensitive; stored in the state. Leave it out (empty) for a key pair that holds only a peer's public key.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				Sensitive:           true,
				PlanModifiers:       []planmodifier.String{pemSemanticPlan{}},
			},
			"key_size": schema.Int64Attribute{
				MarkdownDescription: "Size of the key in bits, computed by core.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{keyDerivedInt64{}},
			},
			"fingerprint": schema.StringAttribute{
				MarkdownDescription: "SHA-1 fingerprint of the public key, computed by core.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{keyDerivedString{}},
			},
			"id": schema.StringAttribute{
				Description: "UUID of the resource.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func convertKeyPairSchemaToStruct(d *keyPairResourceModel) (*ipsec.IPsecKeyPair, error) {
	return &ipsec.IPsecKeyPair{
		Name: d.Name.ValueString(),
		Type: api.SelectedMap(d.KeyType.ValueString()),
		// Sent verbatim, so core stores exactly the configured text.
		PublicKey:  d.PublicKey.ValueString(),
		PrivateKey: d.PrivateKey.ValueString(),
		// KeySize and KeyFingerprint are computed by core on save.
	}, nil
}

func convertKeyPairStructToSchema(d *ipsec.IPsecKeyPair) (*keyPairResourceModel, error) {
	return &keyPairResourceModel{
		Name:        types.StringValue(d.Name),
		KeyType:     types.StringValue(d.Type.String()),
		PublicKey:   newPEMValue(d.PublicKey),
		PrivateKey:  newPEMValue(d.PrivateKey),
		KeySize:     tools.StringToInt64Null(d.KeySize),
		Fingerprint: types.StringValue(d.KeyFingerprint),
	}, nil
}
