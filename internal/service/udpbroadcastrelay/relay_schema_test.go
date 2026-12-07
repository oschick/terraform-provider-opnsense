package udpbroadcastrelay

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
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testRelayID = "0a1b2c3d-0000-4000-8000-000000000004"

func stringSet(t *testing.T, values ...string) types.Set {
	t.Helper()
	var elems []attr.Value
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	set, diags := types.SetValue(types.StringType, elems)
	require.False(t, diags.HasError())
	return set
}

func baseModel(t *testing.T) relayResourceModel {
	return relayResourceModel{
		Enabled:          types.BoolValue(true),
		Interfaces:       stringSet(t, "opt3", "lan"),
		MulticastAddress: stringSet(t, "239.255.255.250"),
		SourceAddress:    types.StringValue(""),
		ListenPort:       types.Int64Value(1900),
		InstanceID:       types.Int64Value(1),
		RevertTTL:        types.BoolValue(false),
		Description:      types.StringValue("SSDPDiscovery"),
		Id:               types.StringValue(testRelayID),
	}
}

// assertModelEqual compares the sets by value, so the order of their elements never matters.
func assertModelEqual(t *testing.T, want, got relayResourceModel) {
	t.Helper()
	assert.True(t, want.Interfaces.Equal(got.Interfaces), "interfaces %s", got.Interfaces)
	assert.True(t, want.MulticastAddress.Equal(got.MulticastAddress), "multicast %s", got.MulticastAddress)
	got.Interfaces, got.MulticastAddress = want.Interfaces, want.MulticastAddress
	assert.Equal(t, want, got)
}

func TestSchemaMatchesModel(t *testing.T) {
	s := relayResourceSchema()
	require.False(t, s.ValidateImplementation(context.Background()).HasError())
	var fields, attrs []string
	rt := reflect.TypeOf(relayResourceModel{})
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

func TestWireFormat(t *testing.T) {
	model := baseModel(t)
	sent, diags := convertRelaySchemaToStruct(context.Background(), &model)
	require.False(t, diags.HasError())
	raw, err := json.Marshal(sent)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, map[string]any{
		"enabled": "1", "interfaces": "lan,opt3", "multicastaddress": "239.255.255.250", "sourceaddress": "",
		"listenport": "1900", "InstanceID": "1", "RevertTTL": "0", "description": "SSDPDiscovery",
	}, payload)
}

// liveRelay is the shape the plugin returns: option maps with "selected" for
// the interfaces (every assigned interface is listed) and the multicast
// addresses, which the get endpoint lists as the stored values only. The
// interfaces are deliberately not in sorted order.
const liveRelay = `{"udpbroadcastrelay":{"enabled":"1",
	"interfaces":{"wan":{"value":"WAN","selected":0},"opt3":{"value":"Media","selected":1},"lan":{"value":"LAN","selected":1}},
	"multicastaddress":{"239.255.255.250":{"value":"239.255.255.250","selected":1}},
	"sourceaddress":"","listenport":"1900","InstanceID":"1","RevertTTL":"0","description":"SSDPDiscovery"}}`

func TestReadNormalisesLiveObject(t *testing.T) {
	r, _ := newFakeResource(t, liveRelay)
	got, err := r.readBack(context.Background(), testRelayID)
	require.NoError(t, err)
	assertModelEqual(t, baseModel(t), *got)
}

func TestReadWithoutMulticastAddressesIsAnEmptySet(t *testing.T) {
	const noMulticast = `{"udpbroadcastrelay":{"enabled":"0",
	"interfaces":{"lan":{"value":"LAN","selected":1},"opt3":{"value":"Media","selected":1}},
	"multicastaddress":{"":{"value":"","selected":1}},
	"sourceaddress":"192.0.2.1","listenport":"1900","InstanceID":"2","RevertTTL":"1","description":""}}`
	r, _ := newFakeResource(t, noMulticast)
	got, err := r.readBack(context.Background(), testRelayID)
	require.NoError(t, err)
	assert.Equal(t, 0, len(got.MulticastAddress.Elements()))
	assert.False(t, got.Enabled.ValueBool())
	assert.True(t, got.RevertTTL.ValueBool())
	assert.Equal(t, "192.0.2.1", got.SourceAddress.ValueString())
	assert.Equal(t, int64(2), got.InstanceID.ValueInt64())
}

func TestRoundTrip(t *testing.T) {
	model := baseModel(t)
	sent, diags := convertRelaySchemaToStruct(context.Background(), &model)
	require.False(t, diags.HasError())
	back, diags := convertRelayStructToSchema(sent)
	require.False(t, diags.HasError())
	back.Id = model.Id
	assertModelEqual(t, model, *back)
}

func TestImportRejectsNonUUIDs(t *testing.T) {
	r := &relayResource{}
	s := relayResourceSchema()
	for id, wantErr := range map[string]bool{"SSDPDiscovery": true, "": true, testRelayID: false} {
		model := baseModel(t)
		raw := tfsdk.State{Schema: s}
		require.False(t, raw.Set(context.Background(), &model).HasError())
		resp := &resource.ImportStateResponse{State: raw}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "id %q: %v", id, resp.Diagnostics)
		if !wantErr {
			var got types.String
			require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
			assert.Equal(t, id, got.ValueString())
		}
	}
}

type fakeCore struct {
	mu     sync.Mutex
	writes []map[string]any
	paths  []string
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

// The fake follows the plugin: add, set and del answer with the reload result
// and add returns no UUID, so the new relay is found through the search.
func newFakeResource(t *testing.T, getBody string) (*relayResource, *fakeCore) {
	t.Helper()
	core := &fakeCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		core.mu.Lock()
		core.paths = append(core.paths, r.Method+" "+r.URL.Path)
		core.mu.Unlock()
		switch r.URL.Path {
		case "/api/udpbroadcastrelay/settings/getRelay/" + testRelayID:
			_, _ = io.WriteString(w, getBody)
		case "/api/udpbroadcastrelay/settings/searchRelay":
			_, _ = io.WriteString(w, `{"rows":[{"uuid":"`+testRelayID+`","InstanceID":"1","status":0}],"rowCount":1}`)
		case "/api/udpbroadcastrelay/settings/addRelay", "/api/udpbroadcastrelay/settings/setRelay/" + testRelayID:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes = append(core.writes, wrapped["udpbroadcastrelay"])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"OK","function":"reload"}`)
		case "/api/udpbroadcastrelay/settings/delRelay/" + testRelayID:
			_, _ = io.WriteString(w, `{"result":"OK","function":"reload"}`)
		default:
			// An unknown UUID answers an empty list.
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return &relayResource{client: opnsense.NewClient(client)}, core
}

func TestCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeResource(t, liveRelay)
	s := relayResourceSchema()

	m := baseModel(t)
	m.Id = types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, cresp)
	require.False(t, cresp.Diagnostics.HasError(), "%v", cresp.Diagnostics)
	assert.Equal(t, "lan,opt3", core.writes[0]["interfaces"])
	var got relayResourceModel
	require.False(t, cresp.State.Get(ctx, &got).HasError())
	assert.Equal(t, testRelayID, got.Id.ValueString(), "the UUID comes from the search, add returns none")
	assert.True(t, core.called("GET /api/udpbroadcastrelay/settings/getRelay/"+testRelayID), "read-back goes through the UUID path")
	assert.False(t, core.called("POST /api/udpbroadcastrelay/service/reconfigure"), "the plugin reloads in the write; there is no reconfigure action")

	m = baseModel(t)
	m.Description = types.StringValue("changed")
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	old := baseModel(t)
	require.False(t, state.Set(ctx, &old).HasError())
	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "changed", core.writes[1]["description"])

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.True(t, core.called("POST /api/udpbroadcastrelay/settings/delRelay/"+testRelayID))
}

func TestReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	r, _ := newFakeResource(t, `[]`)
	s := relayResourceSchema()
	state := tfsdk.State{Schema: s}
	m := baseModel(t)
	require.False(t, state.Set(ctx, &m).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the resource is removed from state")

	_, err := r.readBack(ctx, testRelayID)
	var nf *errs.NotFoundError
	require.ErrorAs(t, err, &nf)
}
