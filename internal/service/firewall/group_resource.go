package firewall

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
var _ resource.Resource = &interfaceGroupResource{}
var _ resource.ResourceWithConfigure = &interfaceGroupResource{}
var _ resource.ResourceWithImportState = &interfaceGroupResource{}
var _ resource.ResourceWithValidateConfig = &interfaceGroupResource{}

func newInterfaceGroupResource() resource.Resource {
	return &interfaceGroupResource{}
}

// interfaceGroupResource defines the resource implementation.
type interfaceGroupResource struct {
	client opnsense.Client
}

func (r *interfaceGroupResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_interface_group"
}

func (r *interfaceGroupResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = interfaceGroupResourceSchema()
}

func (r *interfaceGroupResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
// already reconfigured the service as part of the write.
func (r *interfaceGroupResource) readBack(ctx context.Context, id string) (*interfaceGroupResourceModel, error) {
	live, err := r.client.Firewall().GetGroup(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertInterfaceGroupStructToSchema(live)
	model.Id = types.StringValue(id)
	return model, nil
}

func (r *interfaceGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data *interfaceGroupResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent := convertInterfaceGroupSchemaToStruct(data)

	id, err := r.client.Firewall().AddGroup(ctx, sent)

	// Unset Optional+Computed attributes are unknown in the plan; state takes
	// the live object. When the read-back fails, state takes what was sent so
	// the created object stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id)
		if readErr != nil {
			state = convertInterfaceGroupStructToSchema(sent)
			state.Id = types.StringValue(id)
			if err == nil {
				err = fmt.Errorf("read back: %w", readErr)
			}
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create interface group, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *interfaceGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data *interfaceGroupResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "interface group not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read interface group, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *interfaceGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data *interfaceGroupResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Firewall().UpdateGroup(ctx, data.Id.ValueString(), convertInterfaceGroupSchemaToStruct(data))
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update interface group, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read back interface group, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *interfaceGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data *interfaceGroupResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Firewall().DeleteGroup(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete interface group, got error: %s", err))
		return
	}
}

// ImportState takes the UUID of a user-defined group. The API also lists the
// built-in groups (openvpn, enc0, wireguard) without a UUID; those are not importable.
func (r *interfaceGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected the UUID of a user-defined interface group, got %q. Built-in groups have no UUID and can't be imported.", req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ValidateConfig applies the group name rules of core to a known name.
func (r *interfaceGroupResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data interfaceGroupResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	for _, problem := range groupNameProblems(data.Name) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid group name", problem)
	}
}
