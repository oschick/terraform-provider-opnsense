package tunables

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
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testID = "0a1b2c3d-0000-4000-8000-000000000003"

func baseModel() tunableResourceModel {
	return tunableResourceModel{
		Tunable:     types.StringValue("homelab.canary"),
		Value:       types.StringValue("1"),
		Description: types.StringValue("canary"),
		Id:          types.StringValue(testID),
	}
}

func TestTunableSchema(t *testing.T) {
	s := tunableResourceSchema()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(tunableResourceModel{})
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

func TestTunableSchemaRequiredAndOptional(t *testing.T) {
	attrs := tunableResourceSchema().Attributes
	assert.True(t, attrs["tunable"].IsRequired())
	assert.True(t, attrs["value"].IsRequired())
	desc := attrs["description"].(schema.StringAttribute)
	assert.True(t, desc.IsOptional() && desc.IsComputed())
	assert.Nil(t, desc.Default, "no static default")
	assert.Len(t, desc.PlanModifiers, 1, "UseStateForUnknown")
	id := attrs["id"]
	assert.True(t, id.IsComputed() && !id.IsOptional() && !id.IsRequired())
}

func TestTunableRequiresReplace(t *testing.T) {
	ctx := context.Background()
	s := tunableResourceSchema()
	state, plan := tfsdk.State{Schema: s}, tfsdk.Plan{Schema: s}
	old, changed := baseModel(), baseModel()
	changed.Tunable = types.StringValue("other.key")
	require.False(t, state.Set(ctx, &old).HasError())
	require.False(t, plan.Set(ctx, &changed).HasError())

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
	tun := s.Attributes["tunable"].(schema.StringAttribute)
	assert.True(t, replaced("tunable", tun.PlanModifiers, changed.Tunable, old.Tunable))
	val := s.Attributes["value"].(schema.StringAttribute)
	assert.False(t, replaced("value", val.PlanModifiers, types.StringValue("2"), old.Value))
}

func TestTunableModelRoundTrip(t *testing.T) {
	empty := baseModel()
	empty.Value = types.StringValue("")
	tests := map[string]tunableResourceModel{
		"all fields":  baseModel(),
		"empty value": empty,
	}
	for name, model := range tests {
		t.Run(name, func(t *testing.T) {
			model := model
			back := convertTunableStructToSchema(convertTunableSchemaToStruct(&model))
			back.Id = model.Id
			assert.Equal(t, &model, back)
		})
	}
}

func TestTunableWireFormat(t *testing.T) {
	model := baseModel()
	sent, err := json.Marshal(convertTunableSchemaToStruct(&model))
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(sent, &payload))
	assert.Equal(t, map[string]any{"tunable": "homelab.canary", "value": "1", "descr": "canary"}, payload)
}

func configFor(t *testing.T, m tunableResourceModel) tfsdk.Config {
	t.Helper()
	s := tunableResourceSchema()
	st := tfsdk.State{Schema: s}
	require.False(t, st.Set(context.Background(), &m).HasError())
	return tfsdk.Config{Schema: s, Raw: st.Raw}
}

func TestTunableValidateConfig(t *testing.T) {
	r := &tunableResource{}
	for name, tt := range map[string]struct {
		mutate  func(*tunableResourceModel)
		wantErr bool
	}{
		"valid":                {func(m *tunableResourceModel) {}, false},
		"empty value is valid": {func(m *tunableResourceModel) { m.Value = types.StringValue("") }, false},
		"quote in value":       {func(m *tunableResourceModel) { m.Value = types.StringValue(`a"b`) }, true},
		"unknown value":        {func(m *tunableResourceModel) { m.Value = types.StringUnknown() }, false},
		"empty description":    {func(m *tunableResourceModel) { m.Description = types.StringValue("") }, true},
		"unset description":    {func(m *tunableResourceModel) { m.Description = types.StringNull() }, false},
		"unknown description":  {func(m *tunableResourceModel) { m.Description = types.StringUnknown() }, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := baseModel()
			tt.mutate(&m)
			resp := &resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: configFor(t, m)}, resp)
			assert.Equal(t, tt.wantErr, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		})
	}
}

func TestTunableEmptyTunableRejectedBySchema(t *testing.T) {
	ctx := context.Background()
	attr := tunableResourceSchema().Attributes["tunable"].(schema.StringAttribute)
	for value, wantErr := range map[string]bool{"": true, "net.inet.ip.forwarding": false} {
		var hasErr bool
		for _, v := range attr.Validators {
			resp := &validator.StringResponse{}
			v.ValidateString(ctx, validator.StringRequest{Path: path.Root("tunable"), ConfigValue: types.StringValue(value)}, resp)
			hasErr = hasErr || resp.Diagnostics.HasError()
		}
		assert.Equal(t, wantErr, hasErr, "tunable %q", value)
	}
}

func TestTunableImportRejectsKeysAndNames(t *testing.T) {
	r := &tunableResource{}
	s := tunableResourceSchema()
	md5Key := "5d41402abc4b2a76b9719d911017c592"
	for id, wantErr := range map[string]bool{
		md5Key:                   true,
		"net.inet.ip.forwarding": true,
		"":                       true,
		testID:                   false,
	} {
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

// fakeCore stands in for OPNsense: it serves one stored tunable and records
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

const liveTunable = `{"sysctl":{"tunable":"homelab.canary","value":"1","descr":"canary"}}`

func newFakeResource(t *testing.T, getBody string) (*tunableResource, *fakeCore) {
	t.Helper()
	core := &fakeCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		core.mu.Lock()
		core.paths = append(core.paths, r.Method+" "+r.URL.Path)
		core.mu.Unlock()
		switch r.URL.Path {
		case "/api/core/tunables/getItem/" + testID:
			_, _ = io.WriteString(w, getBody)
		case "/api/core/tunables/addItem", "/api/core/tunables/setItem/" + testID:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes = append(core.writes, wrapped["sysctl"])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testID+`"}`)
		case "/api/core/tunables/delItem/" + testID:
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return &tunableResource{client: opnsense.NewClient(client)}, core
}

func TestTunableCreateReadsBackLiveObject(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeResource(t, liveTunable)
	s := tunableResourceSchema()

	// An unset description is unknown in the plan; core fills it.
	m := baseModel()
	m.Id, m.Description = types.StringUnknown(), types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())

	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	sent := core.last(t)
	assert.Equal(t, "homelab.canary", sent["tunable"])
	assert.Equal(t, "", sent["descr"], "unset description is sent empty")

	var got tunableResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, testID, got.Id.ValueString())
	assert.Equal(t, "canary", got.Description.ValueString())
	assert.Contains(t, core.paths, "GET /api/core/tunables/getItem/"+testID, "read-back goes through the UUID path")
	assert.Contains(t, core.paths, "POST /api/core/tunables/reconfigure")
}

func TestTunableUpdateAndDelete(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeResource(t, liveTunable)
	s := tunableResourceSchema()
	m := baseModel()
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	require.False(t, state.Set(ctx, &m).HasError())

	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "1", core.last(t)["value"])
	assert.Contains(t, core.paths, "POST /api/core/tunables/setItem/"+testID)

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/core/tunables/delItem/"+testID)
}

func TestTunableReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	// A response that is not the tunable object means it is gone.
	r, _ := newFakeResource(t, `[]`)
	s := tunableResourceSchema()
	state := tfsdk.State{Schema: s}
	m := baseModel()
	require.False(t, state.Set(ctx, &m).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the resource is removed from state")
}
