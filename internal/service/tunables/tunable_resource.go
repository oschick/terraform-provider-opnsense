package tunables

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
var _ resource.Resource = &tunableResource{}
var _ resource.ResourceWithConfigure = &tunableResource{}
var _ resource.ResourceWithImportState = &tunableResource{}
var _ resource.ResourceWithValidateConfig = &tunableResource{}

func newTunableResource() resource.Resource {
	return &tunableResource{}
}

// tunableResource defines the resource implementation.
type tunableResource struct {
	client opnsense.Client
}

func (r *tunableResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tunable"
}

func (r *tunableResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = tunableResourceSchema()
}

func (r *tunableResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *tunableResource) readBack(ctx context.Context, id string) (*tunableResourceModel, error) {
	live, err := r.client.Tunables().GetTunable(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertTunableStructToSchema(live)
	model.Id = types.StringValue(id)
	return model, nil
}

// storedID returns the UUID of a stored item for the key, or "". Default
// entries without a stored item are keyed by md5(tunable), not a UUID, and
// don't count.
func (r *tunableResource) storedID(ctx context.Context, tunable string) (string, error) {
	var result struct {
		Rows []struct {
			UUID    string `json:"uuid"`
			Tunable string `json:"tunable"`
		} `json:"rows"`
	}
	_, err := api.Call(r.client.Tunables().Client(), ctx, api.RPCOpts{
		BaseEndpoint:    "/core/tunables/searchItem",
		Method:          "GET",
		QueryParameters: map[string]string{"rowCount": "-1", "current": "1"},
	}, &result)
	if err != nil {
		return "", err
	}
	for _, row := range result.Rows {
		if row.Tunable == tunable && tools.IsUUID(row.UUID) {
			return row.UUID, nil
		}
	}
	return "", nil
}

func (r *tunableResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data *tunableResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent := convertTunableSchemaToStruct(data)

	// Core has no uniqueness rule and the later item wins live, so a second
	// item for the same key would silently fight the first.
	existing, err := r.storedID(ctx, sent.Tunable)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to check for an existing tunable, got error: %s", err))
		return
	}
	if existing != "" {
		resp.Diagnostics.AddError("Tunable already exists",
			fmt.Sprintf("A stored tunable %q already exists with UUID %s. Import it with `terraform import <address> %s` instead of creating a second item.", sent.Tunable, existing, existing))
		return
	}

	id, err := r.client.Tunables().AddTunable(ctx, sent)

	// Unset Optional+Computed attributes are unknown in the plan; state takes
	// the live object. When the read-back fails, state takes what was sent so
	// the created object stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id)
		if readErr != nil {
			state = convertTunableStructToSchema(sent)
			state.Id = types.StringValue(id)
			if err == nil {
				err = fmt.Errorf("read back: %w", readErr)
			}
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create tunable, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *tunableResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data *tunableResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "tunable not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read tunable, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *tunableResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data *tunableResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Tunables().UpdateTunable(ctx, data.Id.ValueString(), convertTunableSchemaToStruct(data))
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update tunable, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read back tunable, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *tunableResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data *tunableResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Tunables().DeleteTunable(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete tunable, got error: %s", err))
		return
	}
}

// ImportState takes the UUID of a stored tunable. Default entries that have no
// stored item are listed under md5(tunable); importing one would make the next
// update call setItem with a key that does not exist, which creates a new item.
func (r *tunableResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected the UUID of a stored tunable, got %q. Default entries without a stored item are keyed by a hash of the name and can't be imported.", req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ValidateConfig rejects what core would store but not round-trip: a quote in
// the value (or a line break) breaks the loader.conf line, "default" is
// rewritten to "" by core, and an empty description is replaced
// by core with the sysctl description, which would drift.
func (r *tunableResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data tunableResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !data.Value.IsUnknown() && !data.Value.IsNull() {
		v := data.Value.ValueString()
		if strings.ContainsAny(v, "\"\n\r") {
			resp.Diagnostics.AddAttributeError(path.Root("value"),
				"Invalid value",
				`"value" must not contain a double quote or a line break: it is written to loader.conf as key="value".`)
		}
		if v == "default" {
			resp.Diagnostics.AddAttributeError(path.Root("value"),
				"Invalid value",
				`Core turns the value "default" into an empty value, which would show as a diff. Use "" for the default.`)
		}
	}
	if !data.Description.IsUnknown() && !data.Description.IsNull() && data.Description.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("description"),
			"Empty description",
			`"description" must not be empty: core fills an empty description from the sysctl description, which would show as a diff. Omit it instead.`)
	}
}
