package settings

import (
	"context"
	"errors"
	"fmt"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &settingsResource{}
var _ resource.ResourceWithConfigure = &settingsResource{}
var _ resource.ResourceWithModifyPlan = &settingsResource{}

func newSettingsResource() resource.Resource {
	return &settingsResource{}
}

// settingsResource manages the declared keys of a settings singleton. It has
// no import: Create adopts the live singleton.
type settingsResource struct {
	tr transport
}

func (r *settingsResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_settings"
}

func (r *settingsResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = settingsResourceSchema()
}

func (r *settingsResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	apiClient, ok := req.ProviderData.(*api.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *api.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	r.tr = apiTransport{client: apiClient}
}

// planValues reads the declared values and apply endpoints from a model. ok is
// false when any of them is still unknown.
func planValues(ctx context.Context, data *settingsResourceModel) (values map[string]string, apply []string, ok bool, err error) {
	if data.Values.IsUnknown() || data.Path.IsUnknown() || data.ModelKey.IsUnknown() || data.Apply.IsUnknown() {
		return nil, nil, false, nil
	}
	raw := map[string]types.String{}
	if diags := data.Values.ElementsAs(ctx, &raw, false); diags.HasError() {
		return nil, nil, false, fmt.Errorf("read values: %v", diags)
	}
	values = make(map[string]string, len(raw))
	for k, v := range raw {
		if v.IsUnknown() || v.IsNull() {
			return nil, nil, false, nil
		}
		values[k] = v.ValueString()
	}
	if !data.Apply.IsNull() {
		var elems []types.String
		if diags := data.Apply.ElementsAs(ctx, &elems, false); diags.HasError() {
			return nil, nil, false, fmt.Errorf("read apply: %v", diags)
		}
		for _, e := range elems {
			if e.IsUnknown() || e.IsNull() {
				return nil, nil, false, nil
			}
			apply = append(apply, e.ValueString())
		}
	}
	return values, apply, true, nil
}

// ModifyPlan warns about every declared key whose live value differs from the
// planned one. This is the adoption feedback in plan logs. It never fails the
// plan: Read and the writes report real errors.
func (r *settingsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.tr == nil || req.Plan.Raw.IsNull() {
		return
	}
	var data settingsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	values, _, ok, err := planValues(ctx, &data)
	if err != nil {
		resp.Diagnostics.AddError("Invalid plan", err.Error())
		return
	}
	if !ok {
		return
	}
	drifted, err := planDrift(ctx, r.tr, data.Path.ValueString(), data.ModelKey.ValueString(), values)
	if err != nil {
		resp.Diagnostics.AddWarning("Cannot compare settings with the live values", err.Error())
		return
	}
	for _, d := range drifted {
		resp.Diagnostics.AddWarning(
			"Live setting differs from the plan",
			fmt.Sprintf("%s: key %q is %q live, planned %q.", data.Path.ValueString(), d.key, d.live, d.planned),
		)
	}
}

// write runs the change and sets data.Applied. It returns an error for any
// failure; data.Applied is false only when the values were saved but an apply
// endpoint failed, which the caller persists so the next apply retries.
func (r *settingsResource) write(ctx context.Context, data *settingsResourceModel, applyPending bool) error {
	data.Applied = types.BoolValue(true)
	values, apply, ok, err := planValues(ctx, data)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("plan still has unknown values")
	}
	err = writeValues(ctx, r.tr, data.Path.ValueString(), data.ModelKey.ValueString(), values, apply, applyPending)
	var applyErr *applyError
	if errors.As(err, &applyErr) {
		data.Applied = types.BoolValue(false)
	}
	return err
}

// finish reports a write result: on an apply failure it still persists the
// state with applied = false (the framework keeps state set alongside an
// error), otherwise a failure leaves state untouched. Create reports an apply
// failure as a warning, because an error would taint the resource.
func finish(ctx context.Context, state *tfsdk.State, diags *diag.Diagnostics, data *settingsResourceModel, title string, err error, warnOnApplyFailure bool) {
	if err != nil {
		if warnOnApplyFailure && !data.Applied.ValueBool() {
			// An error on Create would taint the resource.
			diags.AddWarning(title+": values saved, apply failed; the next apply retries it", err.Error())
		} else {
			diags.AddError(title, err.Error())
		}
		if data.Applied.ValueBool() {
			return
		}
	}
	data.Id = data.Path
	diags.Append(state.Set(ctx, data)...)
}

// Create adopts the singleton: it writes only what differs from live.
func (r *settingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data settingsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.write(ctx, &data, false)
	finish(ctx, &resp.State, &resp.Diagnostics, &data, "Unable to adopt settings", err, true)
	tflog.Trace(ctx, "adopted settings resource")
}

func (r *settingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data settingsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	values, _, ok, err := planValues(ctx, &data)
	if err != nil || !ok {
		resp.Diagnostics.AddError("Invalid state", fmt.Sprintf("cannot read declared values: %v", err))
		return
	}
	read, err := readValues(ctx, r.tr, data.Path.ValueString(), data.ModelKey.ValueString(), values)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read settings", err.Error())
		return
	}
	mapValue, diags := types.MapValueFrom(ctx, types.StringType, read)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Values = mapValue
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Update keeps the prior state on a failure before the values are saved. When
// the values are saved but an apply endpoint fails, it stores the new values
// with applied = false, so the next plan shows a diff and retries the apply.
func (r *settingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data settingsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var prior settingsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// applied = false means an earlier apply endpoint failed: call them again.
	err := r.write(ctx, &data, !prior.Applied.IsNull() && !prior.Applied.ValueBool())
	finish(ctx, &resp.State, &resp.Diagnostics, &data, "Unable to update settings", err, false)
}

// Delete removes the resource from state only.
func (r *settingsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning(
		"Singleton Resource Removed From State Only",
		"The settings singleton cannot be destroyed. The live settings were not changed.",
	)
}
