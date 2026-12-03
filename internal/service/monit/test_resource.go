package monit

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
var _ resource.Resource = &testResource{}
var _ resource.ResourceWithConfigure = &testResource{}
var _ resource.ResourceWithImportState = &testResource{}

func newTestResource() resource.Resource {
	return &testResource{}
}

// testResource defines the resource implementation.
type testResource struct {
	client opnsense.Client
}

func (r *testResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monit_test"
}

func (r *testResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = testResourceSchema()
}

func (r *testResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// readBack fetches the live object after a write. The library controller has
// already reconfigured the service as part of the write. Known limitation: a
// reconfigure that fails after the write was saved is reported as an error but
// not retried, because the next refresh sees the saved object and plans no
// change; there is no applied flag as in opnsense_settings.
func (r *testResource) readBack(ctx context.Context, id string) (*testResourceModel, error) {
	live, err := r.client.Monit().GetTest(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertTestStructToSchema(live)
	model.Id = types.StringValue(id)
	return model, nil
}

func (r *testResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data *testResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent := convertTestSchemaToStruct(data)

	id, err := r.client.Monit().AddTest(ctx, sent)

	// Unset Optional+Computed attributes are unknown in the plan; state takes
	// the live object. When the read-back fails, state takes what was sent so
	// the created object stays tracked.
	var state *testResourceModel
	if id != "" {
		var readErr error
		state, readErr = r.readBack(ctx, id)
		if readErr != nil {
			state = convertTestStructToSchema(sent)
			state.Id = types.StringValue(id)
			if err == nil {
				err = fmt.Errorf("read back: %w", readErr)
			}
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create monit test, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *testResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data *testResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "monit test not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read monit test, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *testResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data *testResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The planned type is unknown when the condition changes; send the stored one.
	var stored types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("type"), &stored)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Type = stored

	err := r.client.Monit().UpdateTest(ctx, data.Id.ValueString(), convertTestSchemaToStruct(data))
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update monit test, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read back monit test, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *testResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data *testResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Monit().DeleteTest(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete monit test, got error: %s", err))
		return
	}
}

func (r *testResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected the UUID of the object, got %q.", req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
