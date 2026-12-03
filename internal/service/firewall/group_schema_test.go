package firewall

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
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

const groupTestID = "0a1b2c3d-0000-4000-8000-000000000003"

func groupSet(values ...string) types.Set {
	elems := make([]types.String, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	set, _ := types.SetValueFrom(context.Background(), types.StringType, elems)
	return set
}

func baseGroupModel() interfaceGroupResourceModel {
	return interfaceGroupResourceModel{
		Name:        types.StringValue("iot_grp"),
		Members:     groupSet("opt1", "opt2"),
		NoGroup:     types.BoolValue(true),
		Sequence:    types.Int64Value(10),
		Description: types.StringValue("d"),
		Id:          types.StringValue(groupTestID),
	}
}

func TestInterfaceGroupSchema(t *testing.T) {
	s := interfaceGroupResourceSchema()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(interfaceGroupResourceModel{})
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

func TestInterfaceGroupSchemaRequiredAndOptional(t *testing.T) {
	attrs := interfaceGroupResourceSchema().Attributes
	for _, name := range []string{"name", "members"} {
		assert.True(t, attrs[name].IsRequired(), name)
	}
	for _, name := range []string{"nogroup", "sequence", "description"} {
		assert.True(t, attrs[name].IsOptional() && attrs[name].IsComputed(), name)
	}
	assert.True(t, attrs["id"].IsComputed())

	// members is non-empty: core requires it.
	members := attrs["members"].(schema.SetAttribute)
	resp := &validator.SetResponse{}
	for _, v := range members.Validators {
		v.ValidateSet(context.Background(), validator.SetRequest{Path: path.Root("members"), ConfigValue: groupSet()}, resp)
	}
	assert.True(t, resp.Diagnostics.HasError(), "an empty members set is rejected")
}

func TestInterfaceGroupNameRenamesInPlace(t *testing.T) {
	ctx := context.Background()
	s := interfaceGroupResourceSchema()
	state, plan := tfsdk.State{Schema: s}, tfsdk.Plan{Schema: s}
	old, renamed := baseGroupModel(), baseGroupModel()
	renamed.Name = types.StringValue("other_grp")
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
	assert.False(t, replaced("name", name.PlanModifiers, renamed.Name, old.Name), "core renames a group in place")
	desc := s.Attributes["description"].(schema.StringAttribute)
	assert.False(t, replaced("description", desc.PlanModifiers, types.StringValue("x"), old.Description))
}

func TestInterfaceGroupModelRoundTrip(t *testing.T) {
	single := baseGroupModel()
	single.Members = groupSet("opt1")
	single.NoGroup, single.Sequence, single.Description = types.BoolValue(false), types.Int64Value(0), types.StringValue("")
	// An empty list is what core returns for a group without members; it
	// must come back as an empty set, not null.
	empty := baseGroupModel()
	empty.Members = groupSet()

	tests := map[string]interfaceGroupResourceModel{
		"several members":       baseGroupModel(),
		"one member and zeros":  single,
		"empty members (state)": empty,
	}
	for name, model := range tests {
		t.Run(name, func(t *testing.T) {
			model := model
			back := convertInterfaceGroupStructToSchema(convertInterfaceGroupSchemaToStruct(&model))
			back.Id = model.Id
			assert.True(t, model.Members.Equal(back.Members), "members: %v != %v", model.Members, back.Members)
			back.Members = model.Members
			assert.Equal(t, &model, back)
		})
	}
}

func TestInterfaceGroupWireFormat(t *testing.T) {
	model := baseGroupModel()
	sent, err := json.Marshal(convertInterfaceGroupSchemaToStruct(&model))
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(sent, &payload))
	assert.Equal(t, "iot_grp", payload["ifname"])
	assert.Equal(t, "opt1,opt2", payload["members"])
	assert.Equal(t, "1", payload["nogroup"])
	assert.Equal(t, "10", payload["sequence"])
	assert.Equal(t, "d", payload["descr"])
}

func TestGroupNameProblems(t *testing.T) {
	tests := []struct {
		name string
		in   types.String
		want int
	}{
		{"plain", types.StringValue("iot_grp"), 0},
		{"digits inside", types.StringValue("grp1a"), 0},
		{"15 characters", types.StringValue(strings.Repeat("a", 15)), 0},
		{"16 characters", types.StringValue(strings.Repeat("a", 16)), 1},
		{"starts with digit", types.StringValue("1grp"), 1},
		{"ends with digit", types.StringValue("grp1"), 1},
		{"hyphen", types.StringValue("my-grp"), 1},
		{"space", types.StringValue("my grp"), 1},
		{"empty", types.StringValue(""), 1},
		{"too long and digit", types.StringValue(strings.Repeat("a", 15) + "1"), 2},
		{"null", types.StringNull(), 0},
		{"unknown", types.StringUnknown(), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Len(t, groupNameProblems(tt.in), tt.want)
		})
	}
}

func groupConfigFor(t *testing.T, m interfaceGroupResourceModel) tfsdk.Config {
	t.Helper()
	s := interfaceGroupResourceSchema()
	st := tfsdk.State{Schema: s}
	require.False(t, st.Set(context.Background(), &m).HasError())
	return tfsdk.Config{Schema: s, Raw: st.Raw}
}

func TestInterfaceGroupValidateConfig(t *testing.T) {
	r := &interfaceGroupResource{}
	for name, tt := range map[string]struct {
		in      types.String
		wantErr bool
	}{
		"valid":    {types.StringValue("iot_grp"), false},
		"digit":    {types.StringValue("grp9"), true},
		"hyphen":   {types.StringValue("a-b"), true},
		"too long": {types.StringValue(strings.Repeat("a", 16)), true},
		"unknown":  {types.StringUnknown(), false},
	} {
		t.Run(name, func(t *testing.T) {
			m := baseGroupModel()
			m.Name = tt.in
			resp := &resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: groupConfigFor(t, m)}, resp)
			assert.Equal(t, tt.wantErr, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		})
	}
}

func TestInterfaceGroupImportRejectsNames(t *testing.T) {
	r := &interfaceGroupResource{}
	s := interfaceGroupResourceSchema()
	for id, wantErr := range map[string]bool{"openvpn": true, "enc0": true, "wireguard": true, "": true, groupTestID: false} {
		resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: groupConfigFor(t, baseGroupModel()).Raw}}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "id %q: %v", id, resp.Diagnostics)
		if !wantErr {
			var got types.String
			require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
			assert.Equal(t, id, got.ValueString())
		}
	}
}

type groupFakeCore struct {
	mu     sync.Mutex
	writes []map[string]any
	paths  []string
}

const liveGroup = `{"group":{"ifname":"iot_grp","members":{"opt1":{"value":"IOT","selected":1},"opt2":{"value":"GUEST","selected":1},"lan":{"value":"LAN","selected":0}},
	"nogroup":"1","sequence":"10","descr":"d"}}`

func newGroupFakeResource(t *testing.T, getBody string) (*interfaceGroupResource, *groupFakeCore) {
	t.Helper()
	core := &groupFakeCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		core.mu.Lock()
		core.paths = append(core.paths, r.Method+" "+r.URL.Path)
		core.mu.Unlock()
		switch r.URL.Path {
		case "/api/firewall/group/getItem/" + groupTestID:
			_, _ = io.WriteString(w, getBody)
		case "/api/firewall/group/addItem", "/api/firewall/group/setItem/" + groupTestID:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes = append(core.writes, wrapped["group"])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+groupTestID+`"}`)
		case "/api/firewall/group/delItem/" + groupTestID:
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return &interfaceGroupResource{client: opnsense.NewClient(client)}, core
}

func TestInterfaceGroupCreateReadsBackLiveObject(t *testing.T) {
	ctx := context.Background()
	r, core := newGroupFakeResource(t, liveGroup)
	s := interfaceGroupResourceSchema()

	// nogroup, sequence and description unset in the configuration are
	// unknown in the plan.
	m := baseGroupModel()
	m.NoGroup, m.Sequence, m.Description, m.Id = types.BoolUnknown(), types.Int64Unknown(), types.StringUnknown(), types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())

	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	core.mu.Lock()
	sent := core.writes[len(core.writes)-1]
	core.mu.Unlock()
	assert.Equal(t, "iot_grp", sent["ifname"])
	assert.Equal(t, "0", sent["sequence"], "an unset sequence is core's default")

	var got interfaceGroupResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, groupTestID, got.Id.ValueString())
	assert.True(t, groupSet("opt1", "opt2").Equal(got.Members), "only selected members are read back: %v", got.Members)
	assert.Equal(t, int64(10), got.Sequence.ValueInt64())
}

func TestInterfaceGroupUpdateAndDelete(t *testing.T) {
	ctx := context.Background()
	r, core := newGroupFakeResource(t, liveGroup)
	s := interfaceGroupResourceSchema()
	m := baseGroupModel()
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	require.False(t, state.Set(ctx, &m).HasError())

	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/firewall/group/setItem/"+groupTestID)

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/firewall/group/delItem/"+groupTestID)
}

func TestInterfaceGroupReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	r, _ := newGroupFakeResource(t, `[]`)
	s := interfaceGroupResourceSchema()
	state := tfsdk.State{Schema: s}
	m := baseGroupModel()
	require.False(t, state.Set(ctx, &m).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the resource is removed from state")
}
