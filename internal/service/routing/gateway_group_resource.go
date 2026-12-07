package routing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	routinglib "github.com/browningluke/opnsense-go/pkg/routing"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &gatewayGroupResource{}
var _ resource.ResourceWithConfigure = &gatewayGroupResource{}
var _ resource.ResourceWithImportState = &gatewayGroupResource{}
var _ resource.ResourceWithValidateConfig = &gatewayGroupResource{}

func newGatewayGroupResource() resource.Resource {
	return &gatewayGroupResource{}
}

// gatewayGroupResource defines the resource implementation.
type gatewayGroupResource struct {
	client opnsense.Client
}

func (r *gatewayGroupResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_routing_gateway_group"
}

func (r *gatewayGroupResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = gatewayGroupResourceSchema()
}

func (r *gatewayGroupResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
//
// The get endpoint offers each tier's options from the active gateways only, so
// a disabled member reads as absent there. The tiers therefore come from the
// search rows, which carry the stored values.
func (r *gatewayGroupResource) readBack(ctx context.Context, id string) (*gatewayGroupResourceModel, error) {
	rows, err := r.client.Routing().GatewayGroupSearch(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rows.Rows {
		if rows.Rows[i].Id == id {
			return readGatewayGroup(ctx, r.client, &rows.Rows[i])
		}
	}
	return nil, &errs.NotFoundError{}
}

// readGatewayGroup builds the model of the group a search row describes: the
// get endpoint supplies the settings, the row the tiers.
func readGatewayGroup(ctx context.Context, client opnsense.Client, stored *routinglib.GatewayGroupSearchRow) (*gatewayGroupResourceModel, error) {
	live, err := client.Routing().GetGatewayGroup(ctx, stored.Id)
	if err != nil {
		return nil, err
	}
	live.Tier1, live.Tier2, live.Tier3 = splitTier(stored.Tier1), splitTier(stored.Tier2), splitTier(stored.Tier3)
	live.Tier4, live.Tier5 = splitTier(stored.Tier4), splitTier(stored.Tier5)

	model, diags := convertGatewayGroupStructToSchema(live)
	if diags.HasError() {
		return nil, diagsError(diags)
	}
	model.Id = types.StringValue(stored.Id)
	return model, nil
}

func splitTier(s string) api.SelectedMapList {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// Core offers a tier's gateways from the configd action `interface gateways
// list`, which caches for 20 s (cache_ttl in actions_interface.conf). A gateway
// created just before the group is not an option yet, and the write fails
// with "Option [x] not in list" on an item field. Such a failure is retried
// for a bounded time; every other error is returned at once.
var (
	tierOptionsRetryFor   = 30 * time.Second
	tierOptionsRetryDelay = 3 * time.Second
)

func isTierOptionError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "not in list") && strings.Contains(msg, "gateway_group.item")
}

func retryTierOptions(ctx context.Context, call func() error) error {
	deadline := time.Now().Add(tierOptionsRetryFor)
	for {
		err := call()
		if err == nil || !isTierOptionError(err) || !time.Now().Add(tierOptionsRetryDelay).Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(tierOptionsRetryDelay):
		}
	}
}

func diagsError(diags diag.Diagnostics) error {
	var all []error
	for _, d := range diags.Errors() {
		all = append(all, fmt.Errorf("%s: %s", d.Summary(), d.Detail()))
	}
	return errors.Join(all...)
}

func (r *gatewayGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data *gatewayGroupResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent, diags := convertGatewayGroupSchemaToStruct(ctx, data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	var id string
	err := retryTierOptions(ctx, func() (err error) {
		id, err = r.client.Routing().AddGatewayGroup(ctx, sent)
		return err
	})

	// The id is computed, so state needs it. When the read-back fails, state
	// takes the plan so the created object stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id)
		if readErr != nil {
			state = data
			state.Id = types.StringValue(id)
			if err == nil {
				err = fmt.Errorf("read back: %w", readErr)
			}
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create gateway group, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *gatewayGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data *gatewayGroupResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "gateway group not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read gateway group, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *gatewayGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data *gatewayGroupResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent, diags := convertGatewayGroupSchemaToStruct(ctx, data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := retryTierOptions(ctx, func() error {
		return r.client.Routing().UpdateGatewayGroup(ctx, data.Id.ValueString(), sent)
	})
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update gateway group, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read back gateway group, got error: %s", err))
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *gatewayGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data *gatewayGroupResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Routing().DeleteGatewayGroup(ctx, data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete gateway group, got error: %s", err))
		return
	}
}

// ImportState takes the UUID of the group.
func (r *gatewayGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected the UUID of a gateway group, got %q.", req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ValidateConfig mirrors what core can't do for us: tier 1 can never be
// cleared once set (core ignores an empty tier 1), so it must hold a member,
// and the tiers are exclusive, so a gateway sits in one tier only. Unknown
// values are not judged.
func (r *gatewayGroupResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data gatewayGroupResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() || data.Members.IsNull() || data.Members.IsUnknown() {
		return
	}

	var members []gatewayGroupMember
	resp.Diagnostics.Append(data.Members.ElementsAs(ctx, &members, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tierOf := map[string]int64{}
	tier1, unknown := false, false
	for _, m := range members {
		if m.Gateway.IsUnknown() || m.Tier.IsUnknown() {
			unknown = true
			continue
		}
		if m.Tier.ValueInt64() == 1 {
			tier1 = true
		}
		if prev, ok := tierOf[m.Gateway.ValueString()]; ok && prev != m.Tier.ValueInt64() {
			resp.Diagnostics.AddAttributeError(path.Root("members"), "Gateway in two tiers",
				fmt.Sprintf("Gateway %q is listed in tier %d and tier %d; a gateway belongs to one tier.",
					m.Gateway.ValueString(), prev, m.Tier.ValueInt64()))
		}
		tierOf[m.Gateway.ValueString()] = m.Tier.ValueInt64()
	}
	if !tier1 && !unknown {
		resp.Diagnostics.AddAttributeError(path.Root("members"), "Tier 1 is empty",
			"At least one member must be in tier 1: core can't clear tier 1 once it is set, so a group without a tier 1 member can't be applied.")
	}
}
