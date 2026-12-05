package interfaces

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/interfaces"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &assignmentResource{}
var _ resource.ResourceWithConfigure = &assignmentResource{}
var _ resource.ResourceWithImportState = &assignmentResource{}
var _ resource.ResourceWithModifyPlan = &assignmentResource{}
var _ resource.ResourceWithValidateConfig = &assignmentResource{}

func newAssignmentResource() resource.Resource {
	return &assignmentResource{}
}

// assignmentResource defines the resource implementation.
type assignmentResource struct {
	client     opnsense.Client
	guard      AssignmentGuard
	configured bool
}

// assignmentWriteMu serialises the queue checks, write and apply of every
// assignment resource in this process. One apply activates every queued
// change, so a concurrent write would otherwise look like a foreign queued
// change.
var assignmentWriteMu sync.Mutex

// errQueuedBefore is returned when changes were queued before our write.
var errQueuedBefore = errors.New("OPNsense has interface assignment changes queued that are not applied, and applying this change would activate them too. " +
	"Review them under Interfaces: Assignments and revert them (or apply them once understood), then retry")

func (r *assignmentResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_interfaces_assignment"
}

func (r *assignmentResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = assignmentResourceSchema()
}

func (r *assignmentResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

	guard, ok := AssignmentGuardFor(apiClient)
	if !ok {
		resp.Diagnostics.AddError("Interface assignment guard missing",
			"The provider did not register its interface assignment guard, so this resource refuses to run. Please report this issue to the provider developers.")
		return
	}

	r.client = opnsense.NewClient(apiClient)
	r.guard = guard
	r.configured = true
}

// refused adds an error and returns true when the guard refuses the operation.
func (r *assignmentResource) refused(diags *diag.Diagnostics, key string, writes bool, devices ...string) bool {
	if err := r.guard.check(key, writes, devices...); err != nil {
		diags.AddError("Interface assignment refused", err.Error())
		return true
	}
	return false
}

// refusedTrack adds an error and returns true when the guard refuses the
// IPv6 track interface.
func (r *assignmentResource) refusedTrack(diags *diag.Diagnostics, track string) bool {
	if err := r.guard.checkTrack(track); err != nil {
		diags.AddAttributeError(path.Root("ipv6_track_interface"), "Interface assignment refused", err.Error())
		return true
	}
	return false
}

// ModifyPlan applies the lockout guard at plan time, so a refused change
// never reaches apply. A destroy is also refused while lock is set, since core
// refuses it without a reason the API returns.
func (r *assignmentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !r.configured {
		return // provider not configured yet; the apply checks again
	}

	var state, plan *assignmentResourceModel
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if !req.Plan.Raw.IsNull() {
		resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}

	key := ""
	var devices []string
	if state != nil {
		key = state.Id.ValueString()
		devices = append(devices, state.Device.ValueString())
	}
	if plan != nil {
		devices = append(devices, plan.Device.ValueString()) // "" while unknown
	}
	writes := state == nil || plan == nil || !req.Plan.Raw.Equal(req.State.Raw)
	if r.refused(&resp.Diagnostics, key, writes, devices...) {
		return
	}
	if writes && plan != nil && r.refusedTrack(&resp.Diagnostics, plan.IPv6TrackInterface.ValueString()) {
		return
	}

	if plan == nil && state != nil && state.Lock.ValueBool() {
		resp.Diagnostics.AddError("Interface assignment locked",
			fmt.Sprintf("Interface %q has lock = true, and OPNsense refuses to remove a locked interface. Apply lock = false first.", key))
	}
}

// ValidateConfig checks the address fields against their types. Core drops an
// address or track setting that its type does not use, so the read-back would
// otherwise fail after the write.
func (r *assignmentResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data assignmentResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	for _, c := range []struct {
		typ, addr string
		static    string
		typAttr   string
		addrAttr  string
		unknown   bool
	}{
		{data.IPv4Type.ValueString(), data.IPv4Address.ValueString(), "staticv4", "ipv4_type", "ipv4_address", data.IPv4Type.IsUnknown() || data.IPv4Address.IsUnknown()},
		{data.IPv6Type.ValueString(), data.IPv6Address.ValueString(), "staticv6", "ipv6_type", "ipv6_address", data.IPv6Type.IsUnknown() || data.IPv6Address.IsUnknown()},
	} {
		if c.unknown {
			continue
		}
		if c.typ == c.static && c.addr == "" {
			resp.Diagnostics.AddAttributeError(path.Root(c.addrAttr), "Missing address",
				fmt.Sprintf("%q is required when %q is %q.", c.addrAttr, c.typAttr, c.static))
		}
		if c.typ != c.static && c.addr != "" {
			resp.Diagnostics.AddAttributeError(path.Root(c.addrAttr), "Address without static type",
				fmt.Sprintf("%q is only allowed when %q is %q.", c.addrAttr, c.typAttr, c.static))
		}
	}

	if data.IPv6Type.IsUnknown() || data.IPv6TrackInterface.IsUnknown() {
		return
	}
	if t := data.IPv6Type.ValueString(); t != "idassoc6" && t != "track6" && data.IPv6TrackInterface.ValueString() != "" {
		resp.Diagnostics.AddAttributeError(path.Root("ipv6_track_interface"), "Track interface without track type",
			`"ipv6_track_interface" is only allowed when "ipv6_type" is "idassoc6" or "track6".`)
	}
}

// writeAndApply runs one write and applies it, holding assignmentWriteMu:
//
//  1. refuse if anything is queued already, since the apply would activate it;
//  2. for an existing interface (key set), read it live and run the guard on
//     the live key and device, so a stale plan or -refresh=false can't bypass it;
//  3. write; the library only queues the change;
//  4. if nothing is queued (description or lock only), stop; if the write
//     queued any interface but ours, stop without applying and name them;
//  5. apply.
//
// It returns the key the write returned (for an add) or key.
func (r *assignmentResource) writeAndApply(ctx context.Context, key string, write func() (string, error)) (string, error) {
	assignmentWriteMu.Lock()
	defer assignmentWriteMu.Unlock()
	c := r.client.Interfaces()

	before, err := c.AssignmentPending(ctx)
	if err != nil {
		return "", fmt.Errorf("check for queued interface changes: %w", err)
	}
	if before.Status != "ok" {
		return "", errQueuedBefore
	}

	if key != "" {
		if !assignmentKeyRe.MatchString(key) {
			return "", fmt.Errorf("the ID %q is not an interface key such as opt3", key)
		}
		live, err := c.GetAssignment(ctx, key)
		if err != nil {
			return "", fmt.Errorf("read interface %q before the write: %w", key, err)
		}
		if err := r.guard.check(key, true, live.Device.String()); err != nil {
			return "", err
		}
	}

	id, err := write()
	if id == "" {
		id = key
	}
	if err != nil {
		return id, err
	}

	after, err := c.AssignmentPending(ctx)
	if err != nil {
		return id, fmt.Errorf("check the queue after the write: %w; the change to %q may be queued but is not applied", err, id)
	}
	if after.Status == "ok" {
		return id, nil // saved directly, nothing to apply
	}
	search, err := c.AssignmentSearch(ctx)
	if err != nil {
		return id, fmt.Errorf("list the queue after the write: %w; the change to %q is queued but not applied", err, id)
	}
	var others []string
	ownListed, ownQueued := false, false
	for _, row := range search.Rows {
		if row.Identifier == id {
			ownListed, ownQueued = true, row.PendingAction != ""
		} else if row.PendingAction != "" {
			others = append(others, fmt.Sprintf("%s (%s)", row.Identifier, row.PendingAction))
		}
	}
	// Fail closed: the queue is pending, so it must be our change. Core leaves a
	// queued delete out of the search, so only "listed but not queued" is unexplained.
	if ownListed && !ownQueued && len(others) == 0 {
		return id, fmt.Errorf("changes are queued, but not for %q and none are listed; nothing was applied. "+
			"Review the queue under Interfaces: Assignments", id)
	}
	if len(others) > 0 {
		sort.Strings(others)
		return id, fmt.Errorf("saving %q also queued changes to other interfaces: %s. Nothing was applied. "+
			"Revert the queued changes under Interfaces: Assignments, then retry", id, strings.Join(others, ", "))
	}

	res, err := c.AssignmentReconfigure(ctx)
	if err != nil {
		return id, fmt.Errorf("apply: %w; the change to %q stays queued", err, id)
	}
	if res.Status != "ok" {
		return id, fmt.Errorf("OPNsense reported %q for the apply; the change to %q stays queued. Review it under Interfaces: Assignments", res.Status, id)
	}
	return id, nil
}

// assignmentDiff returns the JSON keys whose values differ between sent and live.
func assignmentDiff(sent, live *interfaces.Assignment) []string {
	sv, lv := reflect.ValueOf(*sent), reflect.ValueOf(*live)
	var diff []string
	for i := 0; i < sv.NumField(); i++ {
		if sv.Field(i).Interface() != lv.Field(i).Interface() {
			diff = append(diff, strings.Split(sv.Type().Field(i).Tag.Get("json"), ",")[0])
		}
	}
	return diff
}

// readBack fetches the live assignment and, after a write, checks it against
// what was sent. Only the names of differing fields are reported. A queued
// change is an error, so a failed apply never reads as clean.
func (r *assignmentResource) readBack(ctx context.Context, id string, sent *interfaces.Assignment) (*assignmentResourceModel, error) {
	live, err := r.client.Interfaces().GetAssignment(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertAssignmentStructToSchema(live, id)
	if live.PendingAction != "" {
		return model, fmt.Errorf("interface %q has a queued %q change that is not applied. Review it under Interfaces: Assignments and revert or apply it", id, live.PendingAction)
	}
	if sent != nil {
		if diff := assignmentDiff(sent, live); len(diff) > 0 {
			return model, fmt.Errorf("OPNsense saved interface %q but returned different values for: %s; the write did not take effect", id, strings.Join(diff, ", "))
		}
	}
	return model, nil
}

func (r *assignmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data assignmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.refused(&resp.Diagnostics, "", true, data.Device.ValueString()) ||
		r.refusedTrack(&resp.Diagnostics, data.IPv6TrackInterface.ValueString()) {
		return
	}

	sent := convertAssignmentSchemaToStruct(&data)
	id, err := r.writeAndApply(ctx, "", func() (string, error) {
		return r.client.Interfaces().AddAssignment(ctx, sent)
	})

	// When the read-back fails, state takes what was sent so the created
	// assignment stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id, sent)
		if state == nil {
			state = convertAssignmentStructToSchema(sent, id)
		}
		if err == nil {
			err = readErr
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create interface assignment, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *assignmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data assignmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := data.Id.ValueString()
	if r.refused(&resp.Diagnostics, id, false, data.Device.ValueString()) {
		return
	}

	model, err := r.readBack(ctx, id, nil)
	var notFoundError *errs.NotFoundError
	if errors.As(err, &notFoundError) {
		// An interface queued for deletion reads as not found too; only an
		// empty queue proves it is gone.
		pending, pendErr := r.client.Interfaces().AssignmentPending(ctx)
		if pendErr != nil || pending.Status != "ok" {
			resp.Diagnostics.AddError("Interface assignment queued",
				fmt.Sprintf("Interface %q is not found while assignment changes are queued (it may be queued for deletion). Review them under Interfaces: Assignments and revert or apply them.", id))
			return
		}
		tflog.Warn(ctx, "interface assignment not present in remote, removing from state")
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read interface assignment, got error: %s", err))
		return
	}
	// The live device decides an import, where the state has none yet.
	if r.refused(&resp.Diagnostics, id, false, model.Device.ValueString()) {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *assignmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, state assignmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.Id.ValueString()
	if r.refused(&resp.Diagnostics, id, true, state.Device.ValueString(), data.Device.ValueString()) ||
		r.refusedTrack(&resp.Diagnostics, data.IPv6TrackInterface.ValueString()) {
		return
	}

	sent := convertAssignmentSchemaToStruct(&data)
	if _, err := r.writeAndApply(ctx, id, func() (string, error) {
		return "", r.client.Interfaces().UpdateAssignment(ctx, id, sent)
	}); err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update interface assignment, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, id, sent)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to verify interface assignment after update, got error: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *assignmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data assignmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := data.Id.ValueString()
	if r.refused(&resp.Diagnostics, id, true, data.Device.ValueString()) {
		return
	}

	if _, err := r.writeAndApply(ctx, id, func() (string, error) {
		return "", r.client.Interfaces().DeleteAssignment(ctx, id)
	}); err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete interface assignment, got error: %s", err))
		return
	}

	// Read back: the apply must have removed the interface.
	_, err := r.client.Interfaces().GetAssignment(ctx, id)
	var notFoundError *errs.NotFoundError
	if !errors.As(err, &notFoundError) {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Interface %q is still assigned after the delete was applied (read back: %v)", id, err))
	}
}

// ImportState takes the interface key (wan, lan, wwan or optN), which is the
// assignment's ID in the API.
func (r *assignmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !assignmentKeyRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected an interface key such as wan, lan or opt3, got %q. Descriptions and device names are not accepted.", req.ID))
		return
	}
	if r.refused(&resp.Diagnostics, req.ID, false) {
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
