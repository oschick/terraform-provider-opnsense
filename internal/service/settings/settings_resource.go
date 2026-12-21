package settings

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &settingsResource{}
var _ resource.ResourceWithConfigure = &settingsResource{}
var _ resource.ResourceWithModifyPlan = &settingsResource{}
var _ resource.ResourceWithValidateConfig = &settingsResource{}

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

func (r *settingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data settingsResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() || data.Path.IsUnknown() || data.Path.IsNull() || data.Apply.IsUnknown() || data.Apply.IsNull() {
		return
	}
	var elems []types.String
	if diags := data.Apply.ElementsAs(ctx, &elems, false); diags.HasError() {
		return
	}
	for _, e := range elems {
		if e.IsUnknown() || e.IsNull() {
			continue
		}
		if err := validateApply(data.Path.ValueString(), e.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("apply"), "Invalid apply endpoint", err.Error())
		}
	}
}

// ModifyPlan does three things, none of which fails the plan:
//   - keeps the state string for a list value whose configured order differs
//     only, so an order change is no diff;
//   - plans `applied` as unknown on create, when a value changes, or while the
//     prior state is false, and as the state value otherwise, so a failed apply
//     can be reported as false without an inconsistent result;
//   - warns about every declared key that differs from the live value, naming
//     the key only. This is the adoption feedback in plan logs.
func (r *settingsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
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

	var live map[string]liveValue
	if ok && r.tr != nil {
		live, err = fetchLive(ctx, r.tr, data.Path.ValueString(), data.ModelKey.ValueString(), values)
		if err != nil {
			resp.Diagnostics.AddWarning("Cannot compare settings with the live values", err.Error())
			live = nil
		}
	}

	create := req.State.Raw.IsNull()
	var state settingsResourceModel
	var stateValues map[string]string
	if !create {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		stateValues, _, _, _ = planValues(ctx, &state)
	}

	if ok && live != nil && stateValues != nil {
		adjusted := false
		for key, planned := range values {
			prior, has := stateValues[key]
			priorAsLive := liveValue{isList: true, selected: splitList(prior)}
			if has && prior != planned && live[key].isList && priorAsLive.equalsConfigured(planned) {
				values[key] = prior
				adjusted = true
			}
		}
		if adjusted {
			mapValue, diags := types.MapValueFrom(ctx, types.StringType, values)
			resp.Diagnostics.Append(diags...)
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("values"), mapValue)...)
		}
	}

	applied := types.BoolUnknown()
	if ok && !create && !state.Applied.IsNull() && !state.Applied.IsUnknown() && state.Applied.ValueBool() &&
		maps.Equal(values, stateValues) {
		applied = state.Applied
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("applied"), applied)...)

	for _, key := range sortedKeys(values) {
		if live == nil {
			break
		}
		if !live[key].equalsConfigured(values[key]) {
			resp.Diagnostics.AddWarning(
				"Live setting differs from the plan",
				fmt.Sprintf("%s: key %q differs from the live value.", data.Path.ValueString(), key),
			)
		}
	}
}

// write runs the change and sets data.Applied. It returns an error for any
// failure; data.Applied is false only when the values were saved but an apply
// endpoint failed, which the caller persists so the next apply retries. Then it
// waits for wait_for_aliases, even when nothing changed; a failed wait is an
// *aliasWaitError and also sets data.Applied false.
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
	if err != nil || data.WaitForAliases.IsNull() {
		return err
	}
	var aliases []string
	if diags := data.WaitForAliases.ElementsAs(ctx, &aliases, false); diags.HasError() {
		return fmt.Errorf("read wait_for_aliases: %v", diags)
	}
	if err := waitForAliases(ctx, r.tr, aliases, apply); err != nil {
		data.Applied = types.BoolValue(false)
		return &aliasWaitError{err}
	}
	return nil
}

// aliasWaitError reports that the values are saved and applied but an alias
// in wait_for_aliases did not become usable.
type aliasWaitError struct{ err error }

func (e *aliasWaitError) Error() string { return e.err.Error() }
func (e *aliasWaitError) Unwrap() error { return e.err }

// finish reports a write result: on an apply failure it still persists the
// state with applied = false (the framework keeps state set alongside an
// error), otherwise a failure leaves state untouched. Create reports an apply
// failure as a warning, because an error would taint the resource, and a failed
// alias wait as an error without state, so the next apply creates it again.
func finish(ctx context.Context, state *tfsdk.State, diags *diag.Diagnostics, data *settingsResourceModel, title string, err error, warnOnApplyFailure bool) {
	if err != nil {
		var waitErr *aliasWaitError
		if warnOnApplyFailure && errors.As(err, &waitErr) {
			diags.AddError(title, err.Error())
			return
		}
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
	if err != nil {
		resp.Diagnostics.AddError("Invalid state", fmt.Sprintf("cannot read declared values: %v", err))
		return
	}
	if !ok {
		resp.Diagnostics.AddError("Invalid state", "the declared values in state are unknown or null")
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
