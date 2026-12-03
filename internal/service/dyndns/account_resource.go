package dyndns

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
var _ resource.Resource = &accountResource{}
var _ resource.ResourceWithConfigure = &accountResource{}
var _ resource.ResourceWithImportState = &accountResource{}
var _ resource.ResourceWithValidateConfig = &accountResource{}

func newAccountResource() resource.Resource {
	return &accountResource{}
}

// accountResource defines the resource implementation.
type accountResource struct {
	client opnsense.Client
}

func (r *accountResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dyndns_account"
}

func (r *accountResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = accountResourceSchema()
}

func (r *accountResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// readBack fetches the live object after a write. Core never returns the
// password, so the model carries the given one instead. The library controller has
// already reconfigured the service as part of the write. Known limitation: a
// reconfigure that fails after the write was saved is reported as an error but
// not retried, because the next refresh sees the saved object and plans no
// change; there is no applied flag as in opnsense_settings.
func (r *accountResource) readBack(ctx context.Context, id string, password types.String) (*accountResourceModel, error) {
	live, err := r.client.Dyndns().GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertAccountStructToSchema(live)
	model.Id = types.StringValue(id)
	model.Password = password
	return model, nil
}

func (r *accountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data *accountResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent := convertAccountSchemaToStruct(data, data.Password.ValueString())

	id, err := r.client.Dyndns().AddAccount(ctx, sent)

	// Unset Optional+Computed attributes are unknown in the plan; state takes
	// the live object. When the read-back fails, state takes what was sent so
	// the created object stays tracked.
	var state *accountResourceModel
	if id != "" {
		var readErr error
		state, readErr = r.readBack(ctx, id, data.Password)
		if readErr != nil {
			state = convertAccountStructToSchema(sent)
			state.Password = data.Password
			state.Id = types.StringValue(id)
			if err == nil {
				err = fmt.Errorf("read back: %w", readErr)
			}
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create dynamic DNS account, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *accountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data *accountResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString(), data.Password)
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "dynamic DNS account not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read dynamic DNS account, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *accountResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, prior *accountResourceModel

	// Read Terraform plan and prior state data into the models
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Dyndns().UpdateAccount(ctx, data.Id.ValueString(), convertAccountSchemaToStruct(data, passwordToSend(data.Password, prior.Password)))
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update dynamic DNS account, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString(), data.Password)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read back dynamic DNS account, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *accountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data *accountResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Dyndns().DeleteAccount(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete dynamic DNS account, got error: %s", err))
		return
	}
}

func (r *accountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected the UUID of the object, got %q.", req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ValidateConfig rejects checkip = "if" without an interface; core requires it.
func (r *accountResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data accountResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if checkipNeedsInterface(data.Checkip, data.Interface) {
		resp.Diagnostics.AddAttributeError(path.Root("interface"),
			"Missing interface",
			`"interface" is required when "checkip" is "if": the address is read from that interface.`)
	}
}
