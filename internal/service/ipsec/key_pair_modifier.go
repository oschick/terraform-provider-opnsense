package ipsec

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// keysUnchanged reports whether key_type, public_key and private_key in the
// plan equal the prior state (PEM compared semantically). Core recomputes
// key_size and fingerprint only when one of them changes.
func keysUnchanged(ctx context.Context, plan tfsdk.Plan, state tfsdk.State) bool {
	if state.Raw.IsNull() || plan.Raw.IsNull() {
		return false
	}
	var pType, sType types.String
	var pPub, sPub, pPriv, sPriv pemValue
	if state.GetAttribute(ctx, path.Root("key_type"), &sType).HasError() ||
		state.GetAttribute(ctx, path.Root("public_key"), &sPub).HasError() ||
		state.GetAttribute(ctx, path.Root("private_key"), &sPriv).HasError() {
		return false
	}
	if plan.GetAttribute(ctx, path.Root("key_type"), &pType).HasError() ||
		plan.GetAttribute(ctx, path.Root("public_key"), &pPub).HasError() ||
		plan.GetAttribute(ctx, path.Root("private_key"), &pPriv).HasError() {
		return false
	}
	if pType.IsUnknown() || pPub.IsUnknown() || pPriv.IsUnknown() {
		return false
	}
	if !pType.Equal(sType) {
		return false
	}
	for _, p := range [][2]pemValue{{pPub, sPub}, {pPriv, sPriv}} {
		eq, diags := p[0].StringSemanticEquals(ctx, p[1])
		if diags.HasError() || !eq {
			return false
		}
	}
	return true
}

type keyDerivedString struct{}

func (keyDerivedString) Description(context.Context) string {
	return "Keeps the prior value while the key type and keys are unchanged."
}
func (m keyDerivedString) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }
func (keyDerivedString) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.PlanValue.IsUnknown() && !req.StateValue.IsNull() && keysUnchanged(ctx, req.Plan, req.State) {
		resp.PlanValue = req.StateValue
	}
}

type keyDerivedInt64 struct{}

func (keyDerivedInt64) Description(context.Context) string {
	return "Keeps the prior value while the key type and keys are unchanged."
}
func (m keyDerivedInt64) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }
func (keyDerivedInt64) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if req.PlanValue.IsUnknown() && !req.StateValue.IsNull() && keysUnchanged(ctx, req.Plan, req.State) {
		resp.PlanValue = req.StateValue
	}
}

// pemSemanticPlan keeps the prior state value when the configured PEM differs
// from it only in whitespace or line endings, so such a key plans no change
// (core's equality in Create/Read/Update does not run at plan time).
type pemSemanticPlan struct{}

func (pemSemanticPlan) Description(context.Context) string {
	return "Keeps the stored key when the configured one differs only in whitespace."
}
func (m pemSemanticPlan) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }
func (pemSemanticPlan) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.StateValue.IsNull() || req.StateValue.IsUnknown() {
		return
	}
	if normalizePEM(req.ConfigValue.ValueString()) == normalizePEM(req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}
