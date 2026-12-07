package routing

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
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	routinglib "github.com/browningluke/opnsense-go/pkg/routing"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testGroupID = "0a1b2c3d-0000-4000-8000-000000000003"

func memberSet(t *testing.T, pairs ...any) types.Set {
	t.Helper()
	var elems []attr.Value
	for i := 0; i < len(pairs); i += 2 {
		obj, diags := types.ObjectValue(gatewayGroupMemberTypes, map[string]attr.Value{
			"gateway": types.StringValue(pairs[i].(string)),
			"tier":    types.Int64Value(int64(pairs[i+1].(int))),
		})
		require.False(t, diags.HasError())
		elems = append(elems, obj)
	}
	set, diags := types.SetValue(types.ObjectType{AttrTypes: gatewayGroupMemberTypes}, elems)
	require.False(t, diags.HasError())
	return set
}

func baseGroupModel(t *testing.T) gatewayGroupResourceModel {
	return gatewayGroupResourceModel{
		Name:        types.StringValue("WAN_GW_Group"),
		Members:     memberSet(t, "WAN_GW", 1, "WAN2_GW", 1, "LTE_GW", 2),
		Trigger:     types.StringValue("downloss"),
		PoolOptions: types.StringValue("round-robin sticky-address"),
		Description: types.StringValue("uplinks"),
		Id:          types.StringValue(testGroupID),
	}
}

func TestGatewayGroupSchema(t *testing.T) {
	s := gatewayGroupResourceSchema()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(gatewayGroupResourceModel{})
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

func TestGatewayGroupWireFormat(t *testing.T) {
	model := baseGroupModel(t)
	sent, diags := convertGatewayGroupSchemaToStruct(context.Background(), &model)
	require.False(t, diags.HasError())
	raw, err := json.Marshal(sent)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, "WAN2_GW,WAN_GW", payload["item"], "members of a tier are comma-separated")
	assert.Equal(t, "LTE_GW", payload["item2"])
	for _, k := range []string{"item3", "item4", "item5"} {
		assert.Equal(t, "", payload[k], "an empty tier is sent empty so it is cleared")
	}
	assert.Equal(t, "downloss", payload["trigger"])
	assert.Equal(t, "round-robin sticky-address", payload["poolopts"])
	assert.Equal(t, "uplinks", payload["descr"])
	assert.Equal(t, "WAN_GW_Group", payload["name"])
}

// liveGroup is the shape core returns: option maps with "selected" for the
// trigger and pool options, and the tiers as multi-select maps listing every
// gateway. The members are deliberately not in sorted order.
const liveGroup = `{"gateway_group":{"name":"WAN_GW_Group",
	"item":{"WAN_GW":{"value":"WAN_GW","selected":1},"WAN2_GW":{"value":"WAN2_GW","selected":1},"LTE_GW":{"value":"LTE_GW","selected":0}},
	"item2":{"WAN_GW":{"value":"WAN_GW","selected":0},"WAN2_GW":{"value":"WAN2_GW","selected":0},"LTE_GW":{"value":"LTE_GW","selected":1}},
	"item3":{"WAN_GW":{"value":"WAN_GW","selected":0},"WAN2_GW":{"value":"WAN2_GW","selected":0},"LTE_GW":{"value":"LTE_GW","selected":0}},
	"item4":{},"item5":{},
	"trigger":{"down":{"value":"Member Down","selected":0},"downloss":{"value":"Packet Loss","selected":1},"downlatency":{"value":"High Latency","selected":0},"downlosslatency":{"value":"Packet Loss and High Latency","selected":0}},
	"poolopts":{"":{"value":"Default","selected":0},"round-robin":{"value":"Round Robin","selected":0},"round-robin sticky-address":{"value":"Round Robin with Sticky Address","selected":1}},
	"descr":"uplinks"}}`

func TestGatewayGroupReadNormalisesLiveObject(t *testing.T) {
	r, _ := newFakeGroupResource(t, liveGroup)
	got, err := r.readBack(context.Background(), testGroupID)
	require.NoError(t, err)

	want := baseGroupModel(t)
	assert.True(t, want.Members.Equal(got.Members), "members %s", got.Members)
	assert.Equal(t, want.Trigger, got.Trigger)
	assert.Equal(t, want.PoolOptions, got.PoolOptions)
	assert.Equal(t, want.Description, got.Description)
	assert.Equal(t, want.Id, got.Id)
}

func TestGatewayGroupRoundTrip(t *testing.T) {
	model := baseGroupModel(t)
	sent, diags := convertGatewayGroupSchemaToStruct(context.Background(), &model)
	require.False(t, diags.HasError())
	back, diags := convertGatewayGroupStructToSchema(sent)
	require.False(t, diags.HasError())
	back.Id = model.Id
	assert.True(t, model.Members.Equal(back.Members))
	assert.Equal(t, model.Name, back.Name)
	assert.Equal(t, model.Trigger, back.Trigger)
	assert.Equal(t, model.PoolOptions, back.PoolOptions)

	empty, diags := convertGatewayGroupStructToSchema(&routinglib.GatewayGroup{})
	require.False(t, diags.HasError())
	assert.Equal(t, 0, len(empty.Members.Elements()))
}

func TestGatewayGroupImportRejectsNames(t *testing.T) {
	r := &gatewayGroupResource{}
	s := gatewayGroupResourceSchema()
	for id, wantErr := range map[string]bool{"WAN_GW_Group": true, "": true, testGroupID: false} {
		model := baseGroupModel(t)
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

type fakeGroupCore struct {
	mu     sync.Mutex
	writes []map[string]any
	paths  []string
}

func newFakeGroupResource(t *testing.T, getBody string) (*gatewayGroupResource, *fakeGroupCore) {
	t.Helper()
	core := &fakeGroupCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		core.mu.Lock()
		core.paths = append(core.paths, r.Method+" "+r.URL.Path)
		core.mu.Unlock()
		switch r.URL.Path {
		case "/api/routing/group_settings/get/" + testGroupID:
			_, _ = io.WriteString(w, getBody)
		case "/api/routing/group_settings/add", "/api/routing/group_settings/set/" + testGroupID:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes = append(core.writes, wrapped["gateway_group"])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testGroupID+`"}`)
		case "/api/routing/group_settings/del/" + testGroupID:
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return &gatewayGroupResource{client: opnsense.NewClient(client)}, core
}

func TestGatewayGroupCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeGroupResource(t, liveGroup)
	s := gatewayGroupResourceSchema()

	m := baseGroupModel(t)
	m.Id = types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, cresp)
	require.False(t, cresp.Diagnostics.HasError(), "%v", cresp.Diagnostics)
	assert.Equal(t, "LTE_GW", core.writes[0]["item2"])
	var got gatewayGroupResourceModel
	require.False(t, cresp.State.Get(ctx, &got).HasError())
	assert.Equal(t, testGroupID, got.Id.ValueString())
	assert.Contains(t, core.paths, "GET /api/routing/group_settings/get/"+testGroupID, "read-back goes through the UUID path")
	assert.Contains(t, core.paths, "POST /api/routing/group_settings/reconfigure", "a write reconfigures the group endpoint")

	m = baseGroupModel(t)
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	require.False(t, state.Set(ctx, &m).HasError())
	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "WAN_GW_Group", core.writes[1]["name"])

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/routing/group_settings/del/"+testGroupID)
}

func TestGatewayGroupReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	r, _ := newFakeGroupResource(t, `[]`)
	s := gatewayGroupResourceSchema()
	state := tfsdk.State{Schema: s}
	m := baseGroupModel(t)
	require.False(t, state.Set(ctx, &m).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the resource is removed from state")
}
