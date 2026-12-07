package ipsec

import (
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/ipsec"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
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
			"Core returns the private key on read, so a key changed outside Terraform shows as a diff. " +
			"Keys are compared after normalising line endings and the whitespace around each line, so a pasted or imported key plans no diff. " +
			"Core checks that the private key belongs to the public key and rejects the write when it does not.\n\n" +
			"Core does not refuse to delete a key pair that a connection's local or remote authentication still lists in `public_keys`: " +
			"the key pair is removed and the reference is left dangling, so detach the key pair from its authentication entries first.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the key pair; the authentication entries list key pairs by it.",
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
				MarkdownDescription: "Public key in X.509 (PEM) format, including the `-----BEGIN ...-----` and `-----END ...-----` lines.",
				Required:            true,
			},
			"private_key": schema.StringAttribute{
				CustomType:          pemType{},
				MarkdownDescription: "Private key in PEM format that belongs to `public_key`, including the `-----BEGIN ...-----` and `-----END ...-----` lines. Sensitive; stored in the state.",
				Required:            true,
				Sensitive:           true,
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
		Name:       d.Name.ValueString(),
		Type:       api.SelectedMap(d.KeyType.ValueString()),
		PublicKey:  normalizePEM(d.PublicKey.ValueString()),
		PrivateKey: normalizePEM(d.PrivateKey.ValueString()),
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
