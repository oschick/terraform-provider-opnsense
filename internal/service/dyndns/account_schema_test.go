package dyndns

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
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testID = "0a1b2c3d-0000-4000-8000-000000000001"

func stringSet(values ...string) types.Set {
	elems := make([]types.String, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	set, _ := types.SetValueFrom(context.Background(), types.StringType, elems)
	return set
}

func baseModel() accountResourceModel {
	return accountResourceModel{
		Enabled:        types.BoolValue(true),
		Service:        types.StringValue("custom"),
		Protocol:       types.StringValue("dyndns2"),
		Server:         types.StringValue("192.0.2.1"),
		Username:       types.StringValue("user"),
		Password:       types.StringValue("secret"),
		ResourceId:     types.StringValue(""),
		Hostnames:      stringSet("a.example.invalid", "b.example.invalid"),
		Wildcard:       types.BoolValue(true),
		Zone:           types.StringValue(""),
		Checkip:        types.StringValue("if"),
		DynIpv6Host:    types.StringValue(""),
		CheckipTimeout: types.Int64Value(10),
		ForceSsl:       types.BoolValue(false),
		Ttl:            types.Int64Value(300),
		Interface:      types.StringValue("wan"),
		Description:    types.StringValue("d"),
		Id:             types.StringValue(testID),
	}
}

func TestAccountSchema(t *testing.T) {
	s := accountResourceSchema()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(accountResourceModel{})
	for i := 0; i < rt.NumField(); i++ {
		fields = append(fields, rt.Field(i).Tag.Get("tfsdk"))
	}
	for name := range s.Attributes {
		attrs = append(attrs, name)
	}
	sort.Strings(fields)
	sort.Strings(attrs)
	assert.Equal(t, fields, attrs)
	assert.NotContains(t, attrs, "current_ip")
	assert.NotContains(t, attrs, "current_mtime")
}

func TestAccountSchemaRequiredAndPassword(t *testing.T) {
	attrs := accountResourceSchema().Attributes
	for _, name := range []string{"enabled", "wildcard", "checkip", "checkip_timeout", "force_ssl", "ttl", "service"} {
		assert.True(t, attrs[name].IsRequired(), name)
	}
	pw := attrs["password"].(schema.StringAttribute)
	assert.True(t, pw.Optional)
	assert.True(t, pw.Sensitive)
	assert.False(t, pw.Computed)
	assert.False(t, pw.WriteOnly)
}

// Optional attributes other than the password keep the live value: Computed,
// no static default, exactly one plan modifier (UseStateForUnknown).
func TestAccountSchemaKeepsLiveValues(t *testing.T) {
	for name, a := range accountResourceSchema().Attributes {
		if !a.IsOptional() || name == "password" {
			continue
		}
		assert.True(t, a.IsComputed(), name)
		var hasDefault bool
		var modifiers int
		switch v := a.(type) {
		case schema.StringAttribute:
			hasDefault, modifiers = v.Default != nil, len(v.PlanModifiers)
		case schema.SetAttribute:
			hasDefault, modifiers = v.Default != nil, len(v.PlanModifiers)
		default:
			t.Fatalf("%s: unexpected attribute type %T", name, a)
		}
		assert.False(t, hasDefault, "%s must not have a static default", name)
		assert.Equal(t, 1, modifiers, "%s needs UseStateForUnknown", name)
	}
}

func TestAccountModelRoundTrip(t *testing.T) {
	empty := baseModel()
	empty.Hostnames = stringSet()
	empty.Enabled = types.BoolValue(false)
	empty.Wildcard = types.BoolValue(false)
	empty.ForceSsl = types.BoolValue(true)
	empty.Checkip = types.StringValue("web_dyndns")
	empty.Interface = types.StringValue("")

	tests := map[string]accountResourceModel{
		"all fields, several hostnames": baseModel(),
		"empty hostnames":               empty,
	}
	for name, model := range tests {
		t.Run(name, func(t *testing.T) {
			model := model
			st := convertAccountSchemaToStruct(&model, "x")
			assert.Equal(t, "x", st.Password)
			assert.Equal(t, "", st.CurrentIp)
			assert.Equal(t, "", st.CurrentMtime)

			back := convertAccountStructToSchema(st)
			assert.True(t, back.Password.IsNull(), "core never returns the password")
			assert.True(t, model.Hostnames.Equal(back.Hostnames), "hostnames: %v != %v", model.Hostnames, back.Hostnames)
			back.Hostnames, back.Password, back.Id = model.Hostnames, model.Password, model.Id
			assert.Equal(t, &model, back)
		})
	}
}

func TestAccountWireFormat(t *testing.T) {
	model := baseModel()
	sent, err := json.Marshal(convertAccountSchemaToStruct(&model, "tok"))
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(sent, &payload))
	assert.Equal(t, "1", payload["enabled"])
	assert.Equal(t, "0", payload["force_ssl"])
	assert.Equal(t, "300", payload["ttl"])
	assert.Equal(t, "10", payload["checkip_timeout"])
	assert.Equal(t, "a.example.invalid,b.example.invalid", payload["hostnames"])
	assert.Equal(t, "tok", payload["password"])
}

func TestPasswordToSend(t *testing.T) {
	s, null := types.StringValue, types.StringNull()
	tests := []struct {
		name        string
		plan, prior types.String
		want        string
	}{
		{"unchanged", s("a"), s("a"), ""},
		{"changed", s("b"), s("a"), "b"},
		{"newly set (e.g. after import)", s("a"), null, "a"},
		{"removed from config is not a clear", null, s("a"), ""},
		{"never set", null, null, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, passwordToSend(tt.plan, tt.prior))
		})
	}
}

func TestCheckipNeedsInterface(t *testing.T) {
	s := types.StringValue
	assert.True(t, checkipNeedsInterface(s("if"), types.StringNull()))
	assert.True(t, checkipNeedsInterface(s("if"), s("")))
	assert.False(t, checkipNeedsInterface(s("if"), s("wan")))
	assert.False(t, checkipNeedsInterface(s("if"), types.StringUnknown()))
	assert.False(t, checkipNeedsInterface(s("web_dyndns"), types.StringNull()))
	assert.False(t, checkipNeedsInterface(types.StringUnknown(), types.StringNull()))
}

func configFor(t *testing.T, m accountResourceModel) tfsdk.Config {
	t.Helper()
	s := accountResourceSchema()
	st := tfsdk.State{Schema: s}
	require.False(t, st.Set(context.Background(), &m).HasError())
	return tfsdk.Config{Schema: s, Raw: st.Raw}
}

func TestAccountValidateConfig(t *testing.T) {
	r := &accountResource{}
	for name, tt := range map[string]struct {
		mutate  func(*accountResourceModel)
		wantErr bool
	}{
		"if without interface":    {func(m *accountResourceModel) { m.Interface = types.StringNull() }, true},
		"if with empty interface": {func(m *accountResourceModel) { m.Interface = types.StringValue("") }, true},
		"if with interface":       {func(m *accountResourceModel) {}, false},
		"web check, no interface": {func(m *accountResourceModel) {
			m.Checkip, m.Interface = types.StringValue("web_dyndns"), types.StringNull()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := baseModel()
			tt.mutate(&m)
			resp := &resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: configFor(t, m)}, resp)
			assert.Equal(t, tt.wantErr, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			if tt.wantErr {
				assert.Contains(t, resp.Diagnostics.Errors()[0].Summary(), "Missing interface")
			}
		})
	}
}

func TestAccountImportRejectsNonUUID(t *testing.T) {
	r := &accountResource{}
	s := accountResourceSchema()
	for id, wantErr := range map[string]bool{"not-a-uuid": true, "": true, testID: false} {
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

// fakeCore stands in for OPNsense: it serves one account whose password is
// never returned, and records the account bodies written to it.
type fakeCore struct {
	mu     sync.Mutex
	writes []map[string]any
}

func (f *fakeCore) lastPassword(t *testing.T) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.writes)
	return f.writes[len(f.writes)-1]["password"]
}

func newFakeResource(t *testing.T) (*accountResource, *fakeCore) {
	t.Helper()
	return newFakeResourceWith(t, http.StatusOK)
}

// newFakeResourceWith serves the account's get_item with the given status.
func newFakeResourceWith(t *testing.T, getStatus int) (*accountResource, *fakeCore) {
	t.Helper()
	core := &fakeCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/dyndns/accounts/get_item/" + testID:
			if getStatus != http.StatusOK {
				w.WriteHeader(getStatus)
				return
			}
			_, _ = io.WriteString(w, `{"account":{"enabled":"1","service":{"custom":{"value":"Custom","selected":1}},
				"protocol":{"dyndns2":{"value":"dyndns2","selected":1}},"server":"192.0.2.1","username":"user","password":"",
				"resourceId":"","hostnames":{"a.example.invalid":{"value":"a.example.invalid","selected":1}},"wildcard":"1","zone":"","checkip":{"if":{"value":"if","selected":1}},
				"dynipv6host":"","checkip_timeout":"10","force_ssl":"0","ttl":"300","interface":{"wan":{"value":"WAN","selected":1}},
				"description":"d","current_ip":"198.51.100.7","current_mtime":"1"}}`)
		case "/api/dyndns/accounts/add_item", "/api/dyndns/accounts/set_item/" + testID:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes = append(core.writes, wrapped["account"])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testID+`"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return &accountResource{client: opnsense.NewClient(client)}, core
}

func TestAccountReadKeepsStatePassword(t *testing.T) {
	r, _ := newFakeResource(t)
	prior := baseModel()
	s := accountResourceSchema()
	state := tfsdk.State{Schema: s}
	require.False(t, state.Set(context.Background(), &prior).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	var got accountResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, "secret", got.Password.ValueString(), "core returns an empty password; the state value must stay")
}

func TestAccountCreateAndUpdateSendPasswordOnlyWhenChanged(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeResource(t)
	s := accountResourceSchema()

	plan := func(m accountResourceModel) tfsdk.Plan {
		p := tfsdk.Plan{Schema: s}
		require.False(t, p.Set(ctx, &m).HasError())
		return p
	}
	state := func(m accountResourceModel) tfsdk.State {
		st := tfsdk.State{Schema: s}
		require.False(t, st.Set(ctx, &m).HasError())
		return st
	}

	// Create sends the configured password.
	created := baseModel()
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan(created)}, cresp)
	require.False(t, cresp.Diagnostics.HasError(), "%v", cresp.Diagnostics)
	assert.Equal(t, "secret", core.lastPassword(t))
	var after accountResourceModel
	require.False(t, cresp.State.Get(ctx, &after).HasError())
	assert.Equal(t, "secret", after.Password.ValueString())

	// Update with an unchanged password sends "".
	next := baseModel()
	next.Description = types.StringValue("changed")
	uresp := &resource.UpdateResponse{State: state(baseModel())}
	r.Update(ctx, resource.UpdateRequest{Plan: plan(next), State: state(baseModel())}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "", core.lastPassword(t))
	require.False(t, uresp.State.Get(ctx, &after).HasError())
	assert.Equal(t, "secret", after.Password.ValueString())

	// Update with a changed password sends the new one.
	rotated := baseModel()
	rotated.Password = types.StringValue("rotated")
	uresp = &resource.UpdateResponse{State: state(baseModel())}
	r.Update(ctx, resource.UpdateRequest{Plan: plan(rotated), State: state(baseModel())}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "rotated", core.lastPassword(t))
	require.False(t, uresp.State.Get(ctx, &after).HasError())
	assert.Equal(t, "rotated", after.Password.ValueString())
}

func TestAccountCreateReadBackFailureKeepsSentState(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeResourceWith(t, http.StatusInternalServerError)
	s := accountResourceSchema()
	p := tfsdk.Plan{Schema: s}
	m := baseModel()
	require.False(t, p.Set(ctx, &m).HasError())

	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: p}, resp)
	assert.True(t, resp.Diagnostics.HasError(), "a failed read-back is an error")
	assert.Equal(t, "secret", core.lastPassword(t))

	var got accountResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError(), "the created object stays tracked")
	assert.Equal(t, testID, got.Id.ValueString())
	assert.Equal(t, "secret", got.Password.ValueString())
	assert.Equal(t, "d", got.Description.ValueString())
	assert.Equal(t, int64(300), got.Ttl.ValueInt64())
}

func TestAccountReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	// A response that is not the account object means it is gone.
	r := &accountResource{client: notFoundClient(t)}
	s := accountResourceSchema()
	state := tfsdk.State{Schema: s}
	m := baseModel()
	require.False(t, state.Set(ctx, &m).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the resource is removed from state")
}

func notFoundClient(t *testing.T) opnsense.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[]`)
	}))
	t.Cleanup(srv.Close)
	return opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)}))
}
