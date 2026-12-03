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
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testID = "0a1b2c3d-0000-4000-8000-000000000002"

func baseModel() gatewayResourceModel {
	return gatewayResourceModel{
		Name:                      types.StringValue("wan_gw"),
		Description:               types.StringValue("d"),
		Disabled:                  types.BoolValue(true),
		Interface:                 types.StringValue("opt19"),
		IPProtocol:                types.StringValue("inet"),
		Gateway:                   types.StringValue("192.0.2.1"),
		DefaultGW:                 types.BoolValue(false),
		FarGW:                     types.BoolValue(true),
		MonitorDisable:            types.BoolValue(false),
		MonitorNoRoute:            types.BoolValue(true),
		MonitorKillStates:         types.BoolValue(false),
		MonitorKillStatesPriority: types.BoolValue(true),
		Monitor:                   types.StringValue("192.0.2.2"),
		ForceDown:                 types.BoolValue(false),
		NoSync:                    types.BoolValue(true),
		Priority:                  types.Int64Value(200),
		Weight:                    types.Int64Value(3),
		LatencyLow:                types.Int64Value(100),
		LatencyHigh:               types.Int64Value(300),
		LossLow:                   types.Int64Value(5),
		LossHigh:                  types.Int64Value(15),
		Interval:                  types.Int64Value(2),
		TimePeriod:                types.Int64Value(30),
		LossInterval:              types.Int64Value(5),
		DataLength:                types.Int64Value(0),
		Id:                        types.StringValue(testID),
	}
}

func unsetOptionals(m gatewayResourceModel) gatewayResourceModel {
	m.LatencyLow, m.LatencyHigh = types.Int64Null(), types.Int64Unknown()
	m.LossLow, m.LossHigh = types.Int64Null(), types.Int64Null()
	m.Interval, m.TimePeriod = types.Int64Null(), types.Int64Null()
	m.LossInterval, m.DataLength = types.Int64Null(), types.Int64Null()
	return m
}

func TestGatewaySchema(t *testing.T) {
	s := gatewayResourceSchema()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(gatewayResourceModel{})
	for i := 0; i < rt.NumField(); i++ {
		fields = append(fields, rt.Field(i).Tag.Get("tfsdk"))
	}
	for name := range s.Attributes {
		attrs = append(attrs, name)
	}
	sort.Strings(fields)
	sort.Strings(attrs)
	assert.Equal(t, fields, attrs)
	for _, name := range attrs {
		assert.NotContains(t, name, "current_", "virtual fields are not mapped")
	}
}

func TestGatewaySchemaRequiredAndOptional(t *testing.T) {
	attrs := gatewayResourceSchema().Attributes
	// disabled, defaultgw, fargw and monitor_disable are required because a
	// replace creates from configuration only.
	required := map[string]bool{"name": true, "interface": true, "ipprotocol": true, "priority": true, "weight": true,
		"disabled": true, "defaultgw": true, "fargw": true, "monitor_disable": true}
	for name, a := range attrs {
		switch {
		case name == "id":
			assert.True(t, a.IsComputed() && !a.IsOptional() && !a.IsRequired())
		case required[name]:
			assert.True(t, a.IsRequired(), name)
		default:
			// Optional keeps the live value: Computed, no static default,
			// exactly one plan modifier (UseStateForUnknown).
			assert.True(t, a.IsOptional() && a.IsComputed(), name)
			var hasDefault bool
			var modifiers int
			switch v := a.(type) {
			case schema.StringAttribute:
				hasDefault, modifiers = v.Default != nil, len(v.PlanModifiers)
			case schema.BoolAttribute:
				hasDefault, modifiers = v.Default != nil, len(v.PlanModifiers)
			case schema.Int64Attribute:
				hasDefault, modifiers = v.Default != nil, len(v.PlanModifiers)
			default:
				t.Fatalf("%s: unexpected attribute type %T", name, a)
			}
			assert.False(t, hasDefault, "%s must not have a static default", name)
			assert.Equal(t, 1, modifiers, "%s needs UseStateForUnknown", name)
		}
	}
}

func TestGatewayNameRequiresReplace(t *testing.T) {
	ctx := context.Background()
	s := gatewayResourceSchema()
	state, plan := tfsdk.State{Schema: s}, tfsdk.Plan{Schema: s}
	old, renamed := baseModel(), baseModel()
	renamed.Name = types.StringValue("other_gw")
	require.False(t, state.Set(ctx, &old).HasError())
	require.False(t, plan.Set(ctx, &renamed).HasError())

	replaced := func(attr string, mods []planmodifier.String, planV, stateV types.String) bool {
		resp := &planmodifier.StringResponse{PlanValue: planV}
		for _, m := range mods {
			m.PlanModifyString(ctx, planmodifier.StringRequest{
				Path: path.Root(attr), Plan: plan, State: state, Config: tfsdk.Config{Schema: s, Raw: plan.Raw},
				PlanValue: planV, StateValue: stateV, ConfigValue: planV,
			}, resp)
		}
		return resp.RequiresReplace
	}
	name := s.Attributes["name"].(schema.StringAttribute)
	assert.True(t, replaced("name", name.PlanModifiers, renamed.Name, old.Name))
	desc := s.Attributes["description"].(schema.StringAttribute)
	assert.False(t, replaced("description", desc.PlanModifiers, types.StringValue("x"), old.Description))
}

func TestGatewayModelRoundTrip(t *testing.T) {
	zeros := baseModel()
	zeros.Disabled, zeros.FarGW, zeros.MonitorNoRoute = types.BoolValue(false), types.BoolValue(false), types.BoolValue(false)
	zeros.MonitorKillStatesPriority, zeros.NoSync = types.BoolValue(false), types.BoolValue(false)
	zeros.Gateway, zeros.Monitor, zeros.Description = types.StringValue(""), types.StringValue(""), types.StringValue("")

	tests := map[string]gatewayResourceModel{
		"all fields":              baseModel(),
		"empty strings and false": zeros,
	}
	for name, model := range tests {
		t.Run(name, func(t *testing.T) {
			model := model
			back := convertGatewayStructToSchema(convertGatewaySchemaToStruct(&model))
			back.Id = model.Id
			assert.Equal(t, &model, back)
		})
	}

	t.Run("unset optional integers are sent empty and read back null", func(t *testing.T) {
		model := unsetOptionals(baseModel())
		sent := convertGatewaySchemaToStruct(&model)
		for _, v := range []string{sent.LatencyLow, sent.LatencyHigh, sent.LossLow, sent.LossHigh,
			sent.Interval, sent.TimePeriod, sent.LossInterval, sent.DataLength} {
			assert.Equal(t, "", v)
		}
		back := convertGatewayStructToSchema(sent)
		assert.True(t, back.LatencyLow.IsNull() && back.DataLength.IsNull())
	})
}

func TestGatewayWireFormat(t *testing.T) {
	model := baseModel()
	sent, err := json.Marshal(convertGatewaySchemaToStruct(&model))
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(sent, &payload))
	assert.Equal(t, "1", payload["disabled"])
	assert.Equal(t, "wan_gw", payload["name"])
	assert.Equal(t, "d", payload["descr"])
	assert.Equal(t, "opt19", payload["interface"])
	assert.Equal(t, "inet", payload["ipprotocol"])
	assert.Equal(t, "1", payload["fargw"])
	assert.Equal(t, "0", payload["monitor_disable"])
	assert.Equal(t, "200", payload["priority"])
	assert.Equal(t, "30", payload["time_period"])
	assert.Equal(t, "0", payload["data_length"])
	assert.NotContains(t, payload, "current_interval")
}

func TestTimePeriodTooShort(t *testing.T) {
	i := types.Int64Value
	null, unknown := types.Int64Null(), types.Int64Unknown()
	tests := []struct {
		name                     string
		timePeriod, interval, ll types.Int64
		want                     bool
	}{
		{"exactly twice the sum", i(10), i(2), i(3), false},
		{"one below", i(9), i(2), i(3), true},
		{"core defaults 60,1,4", i(60), i(1), i(4), false},
		{"time_period unset uses 60", null, i(2), i(3), false},
		{"time_period unset, interval too large", null, i(21), i(10), true},
		{"interval unset uses 1", i(9), null, i(4), true},
		{"interval unset uses 1, enough", i(10), null, i(4), false},
		{"loss_interval unset uses 4", i(9), i(1), null, true},
		{"loss_interval unset uses 4, enough", i(10), i(1), null, false},
		{"all unset", null, null, null, false},
		{"time_period unknown", unknown, i(2), i(3), false},
		{"interval unknown", i(1), unknown, i(3), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, timePeriodTooShort(tt.timePeriod, tt.interval, tt.ll))
		})
	}
}

func TestLowAboveHigh(t *testing.T) {
	i := types.Int64Value
	null, unknown := types.Int64Null(), types.Int64Unknown()
	tests := []struct {
		name      string
		low, high types.Int64
		want      bool
	}{
		{"equal", i(300), i(300), false},
		{"low above high", i(301), i(300), true},
		{"low unset uses 200, high below", null, i(150), true},
		{"low unset uses 200, high above", null, i(250), false},
		{"high unset uses 500, low above", i(600), null, true},
		{"both unset", null, null, false},
		{"low unknown", unknown, i(1), false},
		{"high unknown", i(600), unknown, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, lowAboveHigh(tt.low, tt.high, defLatencyLow, defLatencyHigh))
		})
	}
	assert.True(t, lowAboveHigh(i(11), null, defLossLow, defLossHigh) == false)
	assert.True(t, lowAboveHigh(i(21), null, defLossLow, defLossHigh))
}

func configFor(t *testing.T, m gatewayResourceModel) tfsdk.Config {
	t.Helper()
	s := gatewayResourceSchema()
	st := tfsdk.State{Schema: s}
	require.False(t, st.Set(context.Background(), &m).HasError())
	return tfsdk.Config{Schema: s, Raw: st.Raw}
}

func TestGatewayValidateConfig(t *testing.T) {
	r := &gatewayResource{}
	for name, tt := range map[string]struct {
		mutate  func(*gatewayResourceModel)
		wantErr bool
	}{
		"valid":                    {func(m *gatewayResourceModel) {}, false},
		"time_period too short":    {func(m *gatewayResourceModel) { m.TimePeriod = types.Int64Value(13) }, true},
		"time_period at the limit": {func(m *gatewayResourceModel) { m.TimePeriod = types.Int64Value(14) }, false},
		"unset values":             {func(m *gatewayResourceModel) { *m = unsetOptionals(*m) }, false},
		"unset interval, short period": {func(m *gatewayResourceModel) {
			*m = unsetOptionals(*m)
			m.TimePeriod = types.Int64Value(9)
		}, true},
		"latency inverted": {func(m *gatewayResourceModel) {
			m.LatencyLow, m.LatencyHigh = types.Int64Value(400), types.Int64Value(300)
		}, true},
		"loss inverted": {func(m *gatewayResourceModel) { m.LossLow, m.LossHigh = types.Int64Value(50), types.Int64Value(40) }, true},
		"unknown interval": {func(m *gatewayResourceModel) {
			m.TimePeriod, m.Interval = types.Int64Value(1), types.Int64Unknown()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := baseModel()
			tt.mutate(&m)
			resp := &resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: configFor(t, m)}, resp)
			assert.Equal(t, tt.wantErr, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			if tt.wantErr {
				assert.NotEmpty(t, resp.Diagnostics.Errors()[0].Summary())
			}
		})
	}
}

func TestGatewayImportRejectsNames(t *testing.T) {
	r := &gatewayResource{}
	s := gatewayResourceSchema()
	for id, wantErr := range map[string]bool{"Null4": true, "WAN_DHCP": true, "": true, "not-a-uuid": true, testID: false} {
		resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: configFor(t, baseModel()).Raw}}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "id %q: %v", id, resp.Diagnostics)
		if !wantErr {
			var got types.String
			require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
			assert.Equal(t, id, got.ValueString())
		}
	}
}

// fakeCore stands in for OPNsense: it serves one stored gateway and records
// the bodies written to it.
type fakeCore struct {
	mu     sync.Mutex
	writes []map[string]any
	paths  []string
}

func (f *fakeCore) last(t *testing.T) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.writes)
	return f.writes[len(f.writes)-1]
}

const liveGateway = `{"gateway_item":{"disabled":"1","name":"wan_gw","descr":"d",
	"interface":{"lan":{"value":"LAN","selected":0},"opt19":{"value":"CANARY","selected":1}},
	"ipprotocol":{"inet":{"value":"IPv4","selected":1},"inet6":{"value":"IPv6","selected":0}},
	"gateway":"192.0.2.1","defaultgw":"0","fargw":"1","monitor_disable":"0","monitor_noroute":"1",
	"monitor_killstates":"0","monitor_killstates_priority":"1","monitor":"192.0.2.2","force_down":"0","nosync":"1",
	"priority":"200","weight":"3","latencylow":"","latencyhigh":"","losslow":"","losshigh":"",
	"interval":"","time_period":"","loss_interval":"","data_length":""}}`

func newFakeResource(t *testing.T, getBody string) (*gatewayResource, *fakeCore) {
	t.Helper()
	core := &fakeCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		core.mu.Lock()
		core.paths = append(core.paths, r.Method+" "+r.URL.Path)
		core.mu.Unlock()
		switch r.URL.Path {
		case "/api/routing/settings/getGateway/" + testID:
			_, _ = io.WriteString(w, getBody)
		case "/api/routing/settings/addGateway", "/api/routing/settings/setGateway/" + testID:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes = append(core.writes, wrapped["gateway_item"])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testID+`"}`)
		case "/api/routing/settings/delGateway/" + testID:
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return &gatewayResource{client: opnsense.NewClient(client)}, core
}

func TestGatewayCreateReadsBackLiveObject(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeResource(t, liveGateway)
	s := gatewayResourceSchema()

	// Optional integers unset in the configuration are unknown in the plan.
	m := unsetOptionals(baseModel())
	m.Id = types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())

	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	sent := core.last(t)
	assert.Equal(t, "", sent["interval"], "unset integers are sent empty")
	assert.Equal(t, "opt19", sent["interface"])

	var got gatewayResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, testID, got.Id.ValueString())
	assert.Equal(t, "opt19", got.Interface.ValueString())
	assert.Equal(t, "inet", got.IPProtocol.ValueString())
	assert.True(t, got.Interval.IsNull())
	assert.Contains(t, core.paths, "GET /api/routing/settings/getGateway/"+testID, "read-back goes through the UUID path")
}

func TestGatewayUpdateAndDelete(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeResource(t, liveGateway)
	s := gatewayResourceSchema()
	m := baseModel()
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	require.False(t, state.Set(ctx, &m).HasError())

	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "wan_gw", core.last(t)["name"])

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/routing/settings/delGateway/"+testID)
}

func TestGatewayReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	// A response that is not the gateway object means it is gone.
	r, _ := newFakeResource(t, `[]`)
	s := gatewayResourceSchema()
	state := tfsdk.State{Schema: s}
	m := baseModel()
	require.False(t, state.Set(ctx, &m).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the resource is removed from state")
}
