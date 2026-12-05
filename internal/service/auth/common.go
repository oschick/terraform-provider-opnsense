package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
)

// base carries the clients shared by the user and group resources.
type base struct {
	api    *api.Client
	client opnsense.Client
}

func (b *base) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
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

	b.api = apiClient
	b.client = opnsense.NewClient(apiClient)
}

func (b *base) guard() (*guard, error) {
	return newGuard(b.api, b.client.Auth())
}

// importChecked imports the UUID in req.ID after the guard check passes.
func importChecked(ctx context.Context, kind string, req resource.ImportStateRequest, resp *resource.ImportStateResponse, check func(id string) error) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID", fmt.Sprintf("Expected the UUID of an OPNsense %s, got %q.", kind, req.ID))
		return
	}
	if err := check(req.ID); err != nil {
		if errors.Is(err, errGone) {
			err = fmt.Errorf("no %s with UUID %s", kind, req.ID)
		}
		resp.Diagnostics.AddError("Import refused", err.Error())
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// differingFields returns the JSON keys present in sent whose wire form
// differs in live, sorted, skipping the keys in skip. OPNsense answers "saved"
// without storing some values, so a differing key means the write did not take
// effect. Only key names are reported, never values.
func differingFields(sent, live any, skip ...string) []string {
	toMap := func(v any) map[string]any {
		raw, _ := json.Marshal(v)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return out
	}
	sm, lm := toMap(sent), toMap(live)
	for _, k := range skip {
		delete(sm, k)
	}
	var diff []string
	for k, v := range sm {
		if !reflect.DeepEqual(v, lm[k]) {
			diff = append(diff, k)
		}
	}
	sort.Strings(diff)
	return diff
}

func idAttr(what string) schema.StringAttribute {
	return schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "UUID of the " + what + ".",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}
