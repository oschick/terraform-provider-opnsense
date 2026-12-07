package ipsec

import (
	"context"
	"errors"
	"fmt"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &keyPairResource{}
var _ resource.ResourceWithConfigure = &keyPairResource{}
var _ resource.ResourceWithImportState = &keyPairResource{}
var _ resource.ResourceWithValidateConfig = &keyPairResource{}

func newKeyPairResource() resource.Resource {
	return &keyPairResource{}
}

// keyPairResource defines the resource implementation.
type keyPairResource struct {
	client opnsense.Client
}

func (r *keyPairResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ipsec_key_pair"
}

func (r *keyPairResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = keyPairResourceSchema()
}

func (r *keyPairResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	apiClient, ok := req.ProviderData.(*api.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *opnsense.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}

	r.client = opnsense.NewClient(apiClient)
}

// readBack fetches the live object after a write, so the state carries what
// core computed (size, fingerprint) and stored.
func (r *keyPairResource) readBack(ctx context.Context, id string) (*keyPairResourceModel, error) {
	live, err := r.client.Ipsec().GetIPsecKeyPair(ctx, id)
	if err != nil {
		return nil, err
	}
	model, err := convertKeyPairStructToSchema(live)
	if err != nil {
		return nil, err
	}
	model.Id = types.StringValue(id)
	return model, nil
}

func (r *keyPairResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data *keyPairResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	keyPair, err := convertKeyPairSchemaToStruct(data)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to parse key pair, got error: %s", err))
		return
	}

	id, err := r.client.Ipsec().AddIPsecKeyPair(ctx, keyPair)

	// The id is computed, so state needs it. When the read-back fails, state
	// takes the plan so the created object stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id)
		if readErr != nil {
			state = data
			state.Id = types.StringValue(id)
			state.KeySize = types.Int64Null()
			state.Fingerprint = types.StringNull()
			if err == nil {
				err = fmt.Errorf("read back: %w", readErr)
			}
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create key pair, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *keyPairResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data *keyPairResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "ipsec key pair not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read ipsec key pair, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *keyPairResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data *keyPairResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	keyPair, err := convertKeyPairSchemaToStruct(data)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to parse key pair, got error: %s", err))
		return
	}

	err = r.client.Ipsec().UpdateIPsecKeyPair(ctx, data.Id.ValueString(), keyPair)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update key pair, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read back key pair, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *keyPairResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data *keyPairResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Ipsec().DeleteIPsecKeyPair(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete ipsec key pair, got error: %s", err))
		return
	}
}

// ImportState takes the UUID of the key pair.
func (r *keyPairResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected the UUID of a key pair, got %q.", req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ValidateConfig requires both keys to be set explicitly. They are optional in
// the schema only so the plan can keep the stored text (see pemSemanticPlan);
// an omitted private_key would otherwise plan empty and clear the live one.
// Unknown values are not judged.
func (r *keyPairResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var pub, priv pemValue
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("public_key"), &pub)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("private_key"), &priv)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if pub.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("public_key"), "Missing required argument",
			"The argument \"public_key\" is required, but no definition was found.")
	} else if !pub.IsUnknown() && normalizePEM(pub.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("public_key"), "Invalid public key", "The public key must not be empty.")
	}
	if priv.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("private_key"), "Missing private key",
			"Set private_key explicitly; use \"\" for a public-key-only pair.")
	}
}
