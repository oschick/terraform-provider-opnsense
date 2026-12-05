package interfaces

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/interfaces"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAssignments is a minimal OPNsense assignment API. Before a write the
// queue holds queuedBefore; after it, queuedAfter (identifier -> action).
// items are the getItem bodies by key; a missing key reads as not found.
type fakeAssignments struct {
	mu           sync.Mutex
	queuedBefore map[string]string
	queuedAfter  map[string]string
	items        map[string]*interfaces.Assignment
	itemsAfter   map[string]*interfaces.Assignment // replaces items after the apply
	addKey       string
	applyStatus  string
	written      bool
	applied      bool
	calls        []string
}

func optionMap(v api.SelectedMap) map[string]any {
	return map[string]any{string(v): map[string]any{"value": string(v), "selected": 1}}
}

func itemBody(a *interfaces.Assignment) map[string]any {
	return map[string]any{"interface": map[string]any{
		"descr": a.Description, "if": optionMap(a.Device), "enable": a.Enable, "lock": a.Lock,
		"type4": optionMap(a.IPv4Type), "ipaddr": a.IPv4Address, "gateway": optionMap(a.IPv4Gateway),
		"type6": optionMap(a.IPv6Type), "ipaddrv6": a.IPv6Address, "gatewayv6": optionMap(a.IPv6Gateway),
		"track6-interface": optionMap(a.TrackInterface), "track6-prefix-id": a.TrackPrefixID,
		"pending_action": a.PendingAction, "identifier": "ignored",
	}}
}

func (f *fakeAssignments) queue() map[string]string {
	if f.applied {
		return nil
	}
	if f.written {
		return f.queuedAfter
	}
	return f.queuedBefore
}

func (f *fakeAssignments) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/interfaces/assignment/")
	f.calls = append(f.calls, r.Method+" "+p)
	var out any
	switch {
	case p == "pending":
		status := "ok"
		if len(f.queue()) > 0 {
			status = "pending"
		}
		out = map[string]string{"status": status}
	case p == "searchItem":
		rows := []map[string]string{}
		for k, a := range f.queue() {
			rows = append(rows, map[string]string{"identifier": k, "if": "x", "pending_action": a})
		}
		out = map[string]any{"rows": rows}
	case strings.HasPrefix(p, "getItem/"):
		items := f.items
		if f.applied && f.itemsAfter != nil {
			items = f.itemsAfter
		}
		if a, ok := items[strings.TrimPrefix(p, "getItem/")]; ok {
			out = itemBody(a)
		} else {
			out = []any{}
		}
	case p == "addItem":
		f.written = true
		out = map[string]string{"result": "saved", "uuid": f.addKey}
	case strings.HasPrefix(p, "setItem/"):
		f.written = true
		out = map[string]string{"result": "saved"}
	case strings.HasPrefix(p, "delItem/"):
		f.written = true
		out = map[string]string{"result": "deleted"}
	case p == "reconfigure":
		f.applied = f.applyStatus == "ok"
		out = map[string]string{"status": f.applyStatus}
	default:
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeAssignments) called(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func newFakeResource(t *testing.T, f *fakeAssignments, g AssignmentGuard) (*assignmentResource, resource.SchemaResponse) {
	t.Helper()
	if f.applyStatus == "" {
		f.applyStatus = "ok"
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	r, sr := assignmentSchemaFor(t)
	r.client = opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, MinBackoff: 1, MaxBackoff: 1}))
	r.guard, r.configured = g, true
	return r, sr
}

func liveOf(m assignmentResourceModel, pending string) *interfaces.Assignment {
	a := convertAssignmentSchemaToStruct(&m)
	a.PendingAction = pending
	return a
}

func runUpdate(t *testing.T, r *assignmentResource, sr resource.SchemaResponse, state, plan assignmentResourceModel) resource.UpdateResponse {
	t.Helper()
	ctx := context.Background()
	st := tfsdk.State{Schema: sr.Schema}
	require.False(t, st.Set(ctx, state).HasError())
	pl := tfsdk.Plan{Schema: sr.Schema}
	require.False(t, pl.Set(ctx, plan).HasError())
	resp := resource.UpdateResponse{State: st}
	r.Update(ctx, resource.UpdateRequest{State: st, Plan: pl}, &resp)
	return resp
}

func TestAssignmentHTTPUpdateRefusedWhenQueuedBefore(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	plan := state
	plan.Description = types.StringValue("changed")
	f := &fakeAssignments{
		queuedBefore: map[string]string{"opt7": "update"},
		items:        map[string]*interfaces.Assignment{"opt3": liveOf(state, "")},
	}
	r, sr := newFakeResource(t, f, AssignmentGuard{})

	resp := runUpdate(t, r, sr, state, plan)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "queued")
	assert.False(t, f.called("POST setItem"), "no write while something is queued")
	assert.False(t, f.called("POST reconfigure"))
}

func TestAssignmentHTTPUpdateOtherKeyQueuedNotApplied(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	plan := state
	plan.IPv4Address = types.StringValue("192.0.2.2/24")
	f := &fakeAssignments{
		queuedAfter: map[string]string{"opt3": "update", "opt7": "update", "lan": "relink"},
		items:       map[string]*interfaces.Assignment{"opt3": liveOf(state, "")},
	}
	r, sr := newFakeResource(t, f, AssignmentGuard{})

	resp := runUpdate(t, r, sr, state, plan)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "lan (relink), opt7 (update)")
	assert.NotContains(t, detail, "opt3 (update)")
	assert.True(t, f.called("POST setItem/opt3"))
	assert.False(t, f.called("POST reconfigure"), "never apply someone else's queued change")
}

func TestAssignmentHTTPUpdateAppliesWhenOnlyOurKeyQueued(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	plan := state
	plan.IPv4Address = types.StringValue("192.0.2.2/24")
	f := &fakeAssignments{
		queuedAfter: map[string]string{"opt3": "update"},
		items:       map[string]*interfaces.Assignment{"opt3": liveOf(state, "")},
		itemsAfter:  map[string]*interfaces.Assignment{"opt3": liveOf(plan, "")},
	}
	r, sr := newFakeResource(t, f, AssignmentGuard{})

	resp := runUpdate(t, r, sr, state, plan)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, f.called("POST reconfigure"))
	var got assignmentResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, plan, got)
}

func TestAssignmentHTTPUpdateNothingQueuedSkipsApply(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	plan := state
	plan.Description = types.StringValue("renamed")
	f := &fakeAssignments{items: map[string]*interfaces.Assignment{"opt3": liveOf(plan, "")}}
	r, sr := newFakeResource(t, f, AssignmentGuard{})
	f.items["opt3"].Device = "vlan01" // live device as in state

	resp := runUpdate(t, r, sr, state, plan)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.False(t, f.called("POST reconfigure"), "a description change is saved without an apply")
}

func TestAssignmentHTTPApplyFailureReported(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	plan := state
	plan.IPv4Address = types.StringValue("192.0.2.2/24")
	f := &fakeAssignments{
		queuedAfter: map[string]string{"opt3": "update"},
		items:       map[string]*interfaces.Assignment{"opt3": liveOf(state, "")},
		applyStatus: "failed",
	}
	r, sr := newFakeResource(t, f, AssignmentGuard{})

	resp := runUpdate(t, r, sr, state, plan)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "stays queued")
}

func TestAssignmentHTTPLiveDeviceRecheck(t *testing.T) {
	// State and plan say vlan01, but the live interface was relinked to the
	// protected vtnet0 (stale plan or -refresh=false): refuse before writing.
	state := assignmentModel("opt3", "vlan01")
	plan := state
	plan.Description = types.StringValue("changed")
	live := liveOf(state, "")
	live.Device = "vtnet0"
	f := &fakeAssignments{items: map[string]*interfaces.Assignment{"opt3": live}}
	r, sr := newFakeResource(t, f, AssignmentGuard{Protected: []string{"vtnet0"}})

	resp := runUpdate(t, r, sr, state, plan)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), `device "vtnet0"`)
	assert.False(t, f.called("POST setItem"))
}

func TestAssignmentHTTPInvalidStateID(t *testing.T) {
	ctx := context.Background()
	f := &fakeAssignments{}
	r, sr := newFakeResource(t, f, AssignmentGuard{})
	st := tfsdk.State{Schema: sr.Schema}
	require.False(t, st.Set(ctx, assignmentModel("opt3,wan", "vlan01")).HasError())
	var resp resource.DeleteResponse
	r.Delete(ctx, resource.DeleteRequest{State: st}, &resp)
	require.True(t, resp.Diagnostics.HasError())
	assert.False(t, f.called("POST delItem"), "core's delItem splits on commas")
}

func runRead(t *testing.T, r *assignmentResource, sr resource.SchemaResponse, state assignmentResourceModel) resource.ReadResponse {
	t.Helper()
	ctx := context.Background()
	st := tfsdk.State{Schema: sr.Schema}
	require.False(t, st.Set(ctx, state).HasError())
	resp := resource.ReadResponse{State: st}
	r.Read(ctx, resource.ReadRequest{State: st}, &resp)
	return resp
}

func TestAssignmentHTTPReadQueuedActionErrors(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	f := &fakeAssignments{
		queuedBefore: map[string]string{"opt3": "update"},
		items:        map[string]*interfaces.Assignment{"opt3": liveOf(state, "update")},
	}
	r, sr := newFakeResource(t, f, AssignmentGuard{})
	resp := runRead(t, r, sr, state)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "queued")
}

func TestAssignmentHTTPReadNotFound(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")

	// Queued for deletion: not found while the queue is not empty -> error, kept.
	f := &fakeAssignments{queuedBefore: map[string]string{"opt3": "delete"}}
	r, sr := newFakeResource(t, f, AssignmentGuard{})
	resp := runRead(t, r, sr, state)
	require.True(t, resp.Diagnostics.HasError())
	assert.False(t, resp.State.Raw.IsNull(), "a queued delete never removes the resource from state")

	// Gone with an empty queue -> removed.
	f = &fakeAssignments{}
	r, sr = newFakeResource(t, f, AssignmentGuard{})
	resp = runRead(t, r, sr, state)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())
}

func runDelete(t *testing.T, r *assignmentResource, sr resource.SchemaResponse, state assignmentResourceModel) resource.DeleteResponse {
	t.Helper()
	ctx := context.Background()
	st := tfsdk.State{Schema: sr.Schema}
	require.False(t, st.Set(ctx, state).HasError())
	resp := resource.DeleteResponse{State: st}
	r.Delete(ctx, resource.DeleteRequest{State: st}, &resp)
	return resp
}

func TestAssignmentHTTPDeleteReadBack(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	newDeleteFake := func(after map[string]*interfaces.Assignment) (*fakeDelete, *assignmentResource, resource.SchemaResponse) {
		f := &fakeDelete{fakeAssignments: fakeAssignments{
			items:      map[string]*interfaces.Assignment{"opt3": liveOf(state, "")},
			itemsAfter: after,
		}}
		r, sr := newFakeResource(t, &f.fakeAssignments, AssignmentGuard{})
		srv := httptest.NewServer(f)
		t.Cleanup(srv.Close)
		r.client = opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, MinBackoff: 1, MaxBackoff: 1}))
		return f, r, sr
	}

	// The queued delete is applied and the interface reads back as gone.
	f, r, sr := newDeleteFake(map[string]*interfaces.Assignment{})
	resp := runDelete(t, r, sr, state)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, f.called("POST delItem/opt3"))
	assert.True(t, f.called("POST reconfigure"))

	// Applied, but the interface is still there: an error, not a silent success.
	_, r, sr = newDeleteFake(map[string]*interfaces.Assignment{"opt3": liveOf(state, "")})
	resp = runDelete(t, r, sr, state)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "still assigned")
}

// fakeDelete reports the queue as pending after a delete while searchItem
// lists nothing, as core does for a queued deletion.
type fakeDelete struct{ fakeAssignments }

func (f *fakeDelete) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/interfaces/assignment/pending" {
		f.mu.Lock()
		status := "ok"
		if f.written && !f.applied {
			status = "pending"
		}
		f.calls = append(f.calls, "GET pending")
		f.mu.Unlock()
		fmt.Fprintf(w, `{"status":%q}`, status)
		return
	}
	f.fakeAssignments.ServeHTTP(w, r)
}

func TestAssignmentHTTPCreateAppliesNewKey(t *testing.T) {
	ctx := context.Background()
	plan := assignmentModel("", "vlan01")
	plan.Id = types.StringUnknown()
	want := assignmentModel("opt4", "vlan01")
	f := &fakeAssignments{
		addKey:      "opt4",
		queuedAfter: map[string]string{"opt4": "update"},
		itemsAfter:  map[string]*interfaces.Assignment{"opt4": liveOf(want, "")},
	}
	r, sr := newFakeResource(t, f, AssignmentGuard{})
	pl := tfsdk.Plan{Schema: sr.Schema}
	require.False(t, pl.Set(ctx, plan).HasError())
	resp := resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema}}
	r.Create(ctx, resource.CreateRequest{Plan: pl}, &resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, f.called("POST reconfigure"))
	var got assignmentResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, want, got)
}

// The queue is pending, but the search lists our key with no action and no
// other key queued: an unexplained change, so nothing is applied.
func TestAssignmentHTTPUnexplainedQueueNotApplied(t *testing.T) {
	state := assignmentModel("opt3", "vlan01")
	plan := state
	plan.IPv4Address = types.StringValue("192.0.2.2/24")
	f := &fakeAssignments{
		queuedAfter: map[string]string{"opt3": ""},
		items:       map[string]*interfaces.Assignment{"opt3": liveOf(state, "")},
	}
	r, sr := newFakeResource(t, f, AssignmentGuard{})

	resp := runUpdate(t, r, sr, state, plan)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "none are listed")
	assert.False(t, f.called("POST reconfigure"), "never apply an unexplained queued change")
}
