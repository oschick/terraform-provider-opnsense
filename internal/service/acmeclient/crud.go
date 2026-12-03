package acmeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/acmeclient"
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// crud implements the shared CRUD flow of the four acmeclient resources. S is
// the library struct, M the resource model. Saving a model only writes the
// configuration: issuing, signing, revoking and registering run through other
// endpoints that no resource calls.
type crud[S, M any] struct {
	client opnsense.Client
	kind   string

	add      func(ctx context.Context, c *acmeclient.Controller, s *S) (string, error)
	get      func(ctx context.Context, c *acmeclient.Controller, id string) (*S, error)
	update   func(ctx context.Context, c *acmeclient.Controller, id string, s *S) error
	del      func(ctx context.Context, c *acmeclient.Controller, id string) error
	toStruct func(m *M) *S
	toModel  func(s *S, id string) *M
}

func (r *crud[S, M]) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// readBack fetches the live object after a write and checks it against what was
// sent. OPNsense answers "saved" without changing anything for some wrong keys,
// so a differing field means the write was a silent no-op. Only the names of
// the differing fields are reported, never values.
func (r *crud[S, M]) readBack(ctx context.Context, id string, sent *S) (*M, error) {
	live, err := r.get(ctx, r.client.Acmeclient(), id)
	if err != nil {
		return nil, err
	}
	model := r.toModel(live, id)
	if sent != nil {
		if diff := differingFields(sent, live); len(diff) > 0 {
			return model, fmt.Errorf("OPNsense saved the %s but returned different values for: %s; the write did not take effect", r.kind, strings.Join(diff, ", "))
		}
	}
	return model, nil
}

// differingFields returns the JSON keys whose wire form differs between a and
// b, sorted. The wire form is what was sent, so list fields compare sorted.
func differingFields(a, b any) []string {
	toMap := func(v any) map[string]any {
		raw, _ := json.Marshal(v)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return out
	}
	am, bm := toMap(a), toMap(b)
	var diff []string
	for k, v := range am {
		if !reflect.DeepEqual(v, bm[k]) {
			diff = append(diff, k)
		}
	}
	sort.Strings(diff)
	return diff
}

func (r *crud[S, M]) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent := r.toStruct(&data)
	id, err := r.add(ctx, r.client.Acmeclient(), sent)

	// Unset Optional+Computed attributes are unknown in the plan; state takes
	// the live object. When the read-back fails, state takes what was sent so
	// the created object stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id, sent)
		if state == nil {
			state = r.toModel(sent, id)
		}
		if err == nil {
			err = readErr
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create %s, got error: %s", r.kind, err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *crud[S, M]) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data M
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var idAttr types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &idAttr)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, idAttr.ValueString(), nil)
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, r.kind+" not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read %s, got error: %s", r.kind, err))
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *crud[S, M]) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var idAttr types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("id"), &idAttr)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := idAttr.ValueString()

	sent := r.toStruct(&data)
	if err := r.update(ctx, r.client.Acmeclient(), id, sent); err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update %s, got error: %s", r.kind, err))
		return
	}

	model, err := r.readBack(ctx, id, sent)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to verify %s after update, got error: %s", r.kind, err))
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *crud[S, M]) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var idAttr types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &idAttr)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.del(ctx, r.client.Acmeclient(), idAttr.ValueString()); err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete %s, got error: %s", r.kind, err))
		return
	}
}

// ImportState takes the UUID of a stored object and makes no API call.
func (r *crud[S, M]) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected the UUID of an ACME client %s, got %q.", r.kind, req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// Schema helpers. Optional attributes are Computed with UseStateForUnknown and
// no static default: unset keeps the live value, and a create sends them empty.

func optString(description string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description + " Unset keeps the live value.",
		Optional:            true,
		Computed:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func optSet(description string) schema.SetAttribute {
	return schema.SetAttribute{
		MarkdownDescription: description + " Unset keeps the live value; `[]` clears it.",
		ElementType:         types.StringType,
		Optional:            true,
		Computed:            true,
		PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
	}
}

func reqString(description string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description, Required: true}
}

func enabledAttr(what string) schema.BoolAttribute {
	return schema.BoolAttribute{MarkdownDescription: "Whether the " + what + " is enabled. Core's own default is `true`.", Required: true}
}

func idAttr(what string) schema.StringAttribute {
	return schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "UUID of the " + what + ".",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}
