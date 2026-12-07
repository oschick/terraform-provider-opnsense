package dhcrelay

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"sync"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testDestID  = "0a1b2c3d-0000-4000-8000-000000000001"
	testRelayID = "0a1b2c3d-0000-4000-8000-000000000002"
)

func serverSet(t *testing.T, servers ...string) types.Set {
	t.Helper()
	var elems []attr.Value
	for _, s := range servers {
		elems = append(elems, types.StringValue(s))
	}
	set, diags := types.SetValue(types.StringType, elems)
	require.False(t, diags.HasError())
	return set
}

func baseDestinationModel(t *testing.T) destinationResourceModel {
	return destinationResourceModel{
		Name:    types.StringValue("Technitium"),
		Servers: serverSet(t, "192.0.2.2", "192.0.2.1"),
		Id:      types.StringValue(testDestID),
	}
}

func baseRelayModel() relayResourceModel {
	return relayResourceModel{
		Enabled:      types.BoolValue(true),
		Interface:    types.StringValue("opt3"),
		Destination:  types.StringValue(testDestID),
		AgentInfo:    types.BoolValue(false),
		CircuitID:    types.StringValue("circuit"),
		RemoteID:     types.StringValue(""),
		CarpDependOn: types.StringValue(""),
		Id:           types.StringValue(testRelayID),
	}
}

func assertSchemaMatchesModel(t *testing.T, s schema.Schema, model any) {
	t.Helper()
	require.False(t, s.ValidateImplementation(context.Background()).HasError())
	var fields, attrs []string
	rt := reflect.TypeOf(model)
	for i := 0; i < rt.NumField(); i++ {
		fields = append(fields, rt.Field(i).Tag.Get("tfsdk"))
	}
	for name := range s.Attributes {
		attrs = append(attrs, name)
	}
	sort.Strings(fields)
	sort.Strings(attrs)
	assert.Equal(t, fields, attrs)
}

func TestSchemasMatchModels(t *testing.T) {
	assertSchemaMatchesModel(t, destinationResourceSchema(), destinationResourceModel{})
	assertSchemaMatchesModel(t, relayResourceSchema(), relayResourceModel{})
}

func TestDestinationWireFormat(t *testing.T) {
	model := baseDestinationModel(t)
	sent, diags := convertDestinationSchemaToStruct(context.Background(), &model)
	require.False(t, diags.HasError())
	raw, err := json.Marshal(sent)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, "Technitium", payload["name"])
	assert.Equal(t, "192.0.2.1,192.0.2.2", payload["server"], "servers are comma-separated and sorted")
}

func TestRelayWireFormat(t *testing.T) {
	model := baseRelayModel()
	sent, diags := convertRelaySchemaToStruct(&model)
	require.False(t, diags.HasError())
	raw, err := json.Marshal(sent)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, map[string]any{
		"enabled": "1", "interface": "opt3", "destination": testDestID, "agent_info": "0",
		"circuit_id": "circuit", "remote_id": "", "carp_depend_on": "",
	}, payload)
}

// liveDestination and liveRelay are the shapes core returns: option maps with
// "selected", servers as a map keyed by address, the interface from the list
// of every assigned interface and the destination from the list of every
// destination.
const liveDestination = `{"destination":{"name":"Technitium",
	"server":{"192.0.2.2":{"value":"192.0.2.2","selected":1},"192.0.2.1":{"value":"192.0.2.1","selected":1}}}}`

const liveRelay = `{"relay":{"enabled":"1",
	"interface":{"lan":{"value":"LAN","selected":0},"opt3":{"value":"Media","selected":1},"wan":{"value":"WAN","selected":0}},
	"destination":{"` + testDestID + `":{"value":"Technitium","selected":1},"0a1b2c3d-0000-4000-8000-0000000000ff":{"value":"Other","selected":0}},
	"agent_info":"0","circuit_id":"circuit","remote_id":"",
	"carp_depend_on":{"":{"value":"None","selected":1},"4fe5e5de-0000-4000-8000-000000000009":{"value":"[192.0.2.9] on LAN","selected":0}}}}`

func TestReadNormalisesLiveObjects(t *testing.T) {
	core := newFakeCore(t, liveDestination, liveRelay)

	d := &destinationResource{client: core.client}
	gotDest, err := d.readBack(context.Background(), testDestID)
	require.NoError(t, err)
	want := baseDestinationModel(t)
	assert.True(t, want.Servers.Equal(gotDest.Servers), "servers %s", gotDest.Servers)
	assert.Equal(t, want.Name, gotDest.Name)
	assert.Equal(t, want.Id, gotDest.Id)

	r := &relayResource{client: core.client}
	gotRelay, err := r.readBack(context.Background(), testRelayID)
	require.NoError(t, err)
	assert.Equal(t, baseRelayModel(), *gotRelay)
}

func TestDestinationEmptyServerListReadsEmpty(t *testing.T) {
	got, diags := convertDestinationStructToSchema(mustDestination(t, `{"name":"x","server":{"":{"value":"","selected":1}}}`))
	require.False(t, diags.HasError())
	assert.Equal(t, 0, len(got.Servers.Elements()))
}

func TestRoundTrip(t *testing.T) {
	dm := baseDestinationModel(t)
	sentDest, _ := convertDestinationSchemaToStruct(context.Background(), &dm)
	backDest, _ := convertDestinationStructToSchema(sentDest)
	assert.True(t, dm.Servers.Equal(backDest.Servers))

	rm := baseRelayModel()
	sentRelay, _ := convertRelaySchemaToStruct(&rm)
	backRelay, _ := convertRelayStructToSchema(sentRelay)
	backRelay.Id = rm.Id
	assert.Equal(t, rm, *backRelay)
}

func TestImportRejectsNonUUIDs(t *testing.T) {
	cases := map[string]resource.Resource{"destination": &destinationResource{}, "relay": &relayResource{}}
	schemas := map[string]schema.Schema{"destination": destinationResourceSchema(), "relay": relayResourceSchema()}
	for kind, r := range cases {
		for id, wantErr := range map[string]bool{"Technitium": true, "": true, testDestID: false} {
			raw := tfsdk.State{Schema: schemas[kind]}
			if kind == "destination" {
				m := baseDestinationModel(t)
				require.False(t, raw.Set(context.Background(), &m).HasError())
			} else {
				m := baseRelayModel()
				require.False(t, raw.Set(context.Background(), &m).HasError())
			}
			resp := &resource.ImportStateResponse{State: raw}
			r.(resource.ResourceWithImportState).ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
			assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "%s id %q: %v", kind, id, resp.Diagnostics)
			if !wantErr {
				var got types.String
				require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
				assert.Equal(t, id, got.ValueString())
			}
		}
	}
}

type fakeCore struct {
	mu     sync.Mutex
	writes map[string][]map[string]any
	paths  []string
	client opnsense.Client
}

func (c *fakeCore) called(path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.paths {
		if p == path {
			return true
		}
	}
	return false
}

func newFakeCore(t *testing.T, destBody, relayBody string) *fakeCore {
	t.Helper()
	core := &fakeCore{writes: map[string][]map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		core.mu.Lock()
		core.paths = append(core.paths, r.Method+" "+r.URL.Path)
		core.mu.Unlock()
		write := func(monad, id string) {
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes[monad] = append(core.writes[monad], wrapped[monad])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+id+`"}`)
		}
		switch r.URL.Path {
		case "/api/dhcrelay/settings/getDest/" + testDestID:
			_, _ = io.WriteString(w, destBody)
		case "/api/dhcrelay/settings/getRelay/" + testRelayID:
			_, _ = io.WriteString(w, relayBody)
		case "/api/dhcrelay/settings/addDest", "/api/dhcrelay/settings/setDest/" + testDestID:
			write("destination", testDestID)
		case "/api/dhcrelay/settings/addRelay", "/api/dhcrelay/settings/setRelay/" + testRelayID:
			write("relay", testRelayID)
		case "/api/dhcrelay/settings/delDest/" + testDestID, "/api/dhcrelay/settings/delRelay/" + testRelayID:
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		case "/api/dhcrelay/service/reconfigure":
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		default:
			// An unknown UUID answers an empty list.
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(srv.Close)
	core.client = opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)}))
	return core
}

func TestDestinationCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	core := newFakeCore(t, liveDestination, liveRelay)
	r := &destinationResource{client: core.client}
	s := destinationResourceSchema()

	m := baseDestinationModel(t)
	m.Id = types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, cresp)
	require.False(t, cresp.Diagnostics.HasError(), "%v", cresp.Diagnostics)
	assert.Equal(t, "192.0.2.1,192.0.2.2", core.writes["destination"][0]["server"])
	var got destinationResourceModel
	require.False(t, cresp.State.Get(ctx, &got).HasError())
	assert.Equal(t, testDestID, got.Id.ValueString())
	assert.True(t, core.called("GET /api/dhcrelay/settings/getDest/"+testDestID), "read-back goes through the UUID path")
	assert.True(t, core.called("POST /api/dhcrelay/service/reconfigure"), "a write reconfigures the service")

	m = baseDestinationModel(t)
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	require.False(t, state.Set(ctx, &m).HasError())
	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.True(t, core.called("POST /api/dhcrelay/settings/setDest/"+testDestID))

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.True(t, core.called("POST /api/dhcrelay/settings/delDest/"+testDestID))
}

func TestRelayCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	core := newFakeCore(t, liveDestination, liveRelay)
	r := &relayResource{client: core.client}
	s := relayResourceSchema()

	m := baseRelayModel()
	m.Id = types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, cresp)
	require.False(t, cresp.Diagnostics.HasError(), "%v", cresp.Diagnostics)
	assert.Equal(t, "opt3", core.writes["relay"][0]["interface"])
	assert.Equal(t, testDestID, core.writes["relay"][0]["destination"])
	var got relayResourceModel
	require.False(t, cresp.State.Get(ctx, &got).HasError())
	assert.Equal(t, baseRelayModel(), got)
	assert.True(t, core.called("POST /api/dhcrelay/service/reconfigure"), "a write reconfigures the service")

	m = baseRelayModel()
	m.CircuitID = types.StringValue("other")
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	old := baseRelayModel()
	require.False(t, state.Set(ctx, &old).HasError())
	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "other", core.writes["relay"][1]["circuit_id"])

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.True(t, core.called("POST /api/dhcrelay/settings/delRelay/"+testRelayID))
}

func TestReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	core := newFakeCore(t, `[]`, `[]`)

	rs := relayResourceSchema()
	state := tfsdk.State{Schema: rs}
	m := baseRelayModel()
	require.False(t, state.Set(ctx, &m).HasError())
	resp := &resource.ReadResponse{State: state}
	(&relayResource{client: core.client}).Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the relay is removed from state")

	ds := destinationResourceSchema()
	dstate := tfsdk.State{Schema: ds}
	dm := baseDestinationModel(t)
	require.False(t, dstate.Set(ctx, &dm).HasError())
	dresp := &resource.ReadResponse{State: dstate}
	(&destinationResource{client: core.client}).Read(ctx, resource.ReadRequest{State: dstate}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.True(t, dresp.State.Raw.IsNull(), "the destination is removed from state")

	_, err := (&relayResource{client: core.client}).readBack(ctx, testRelayID)
	var nf *errs.NotFoundError
	require.ErrorAs(t, err, &nf)
}
