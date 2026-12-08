package interfaces

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/interfaces"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assignmentModel(id, device string) assignmentResourceModel {
	return assignmentResourceModel{
		Id:                 types.StringValue(id),
		Device:             types.StringValue(device),
		Description:        types.StringValue("iac_acc"),
		Enabled:            types.BoolValue(true),
		Lock:               types.BoolValue(false),
		IPv4Type:           types.StringValue("staticv4"),
		IPv4Address:        types.StringValue("192.0.2.1/24"),
		IPv4Gateway:        types.StringValue(""),
		IPv6Type:           types.StringValue("idassoc6"),
		IPv6Address:        types.StringValue(""),
		IPv6Gateway:        types.StringValue(""),
		IPv6TrackInterface: types.StringValue("opt9"),
		IPv6TrackPrefixID:  types.StringValue("0x1f"),
	}
}

// getItemFixture has the shape of a 26.7 getItem response: option fields are
// maps with a selected flag, booleans are "0"/"1" strings.
const getItemFixture = `{"interface":{
 "descr":"iac_acc","identifier":"opt1","pending_action":"","icon":"x","optgroup":"VLAN",
 "if":{"vtnet0":{"value":"vtnet0","selected":0},"vlan0.4093":{"value":"vlan0.4093","selected":1}},
 "lock":"0","enable":"1","blockpriv":"0","mtu":"",
 "type4":{"":{"value":"None","selected":0},"staticv4":{"value":"Static IPv4","selected":1},"dhcp":{"value":"DHCP","selected":0}},
 "type6":{"":{"value":"None","selected":0},"idassoc6":{"value":"Identity association","selected":1}},
 "ipaddr":"192.0.2.1/24","ipaddrv6":"",
 "gateway":{"":{"value":"None","selected":1}},
 "gatewayv6":{"":{"value":"None","selected":1}},
 "track6-interface":{"":{"value":"None","selected":0},"opt9":{"value":"OPT9","selected":1}},
 "track6-prefix-id":"0x1f",
 "disablevlanhwfilter":[{"value":"Enable","selected":1},{"value":"Disable","selected":0}]
}}`

func TestAssignmentPayloadRoundTrip(t *testing.T) {
	want := assignmentModel("opt1", "vlan0.4093")

	// Model -> wire: the posted body carries exactly the mapped keys.
	body, err := json.Marshal(map[string]any{"interface": convertAssignmentSchemaToStruct(&want)})
	require.NoError(t, err)
	var posted map[string]map[string]string
	require.NoError(t, json.Unmarshal(body, &posted))
	assert.Equal(t, map[string]string{
		"descr": "iac_acc", "if": "vlan0.4093", "enable": "1", "lock": "0",
		"type4": "staticv4", "ipaddr": "192.0.2.1/24", "gateway": "",
		"type6": "idassoc6", "ipaddrv6": "", "gatewayv6": "",
		"track6-interface": "opt9", "track6-prefix-id": "0x1f",
	}, posted["interface"])

	// Wire -> model: a getItem response reads back to the same model.
	var resp map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(getItemFixture), &resp))
	live := &interfaces.Assignment{}
	require.NoError(t, json.Unmarshal(resp["interface"], live))
	assert.Equal(t, want, *convertAssignmentStructToSchema(live, "opt1"))
	assert.Empty(t, assignmentDiff(convertAssignmentSchemaToStruct(&want), live))
}

func TestAssignmentDiffNamesKeysOnly(t *testing.T) {
	m := assignmentModel("opt1", "vlan0.4093")
	sent := convertAssignmentSchemaToStruct(&m)
	live := *sent
	live.IPv4Address = "198.51.100.1/24"
	live.Device = api.SelectedMap("vtnet1")
	assert.Equal(t, []string{"if", "ipaddr"}, assignmentDiff(sent, &live))
}

func TestAssignmentGuardCheck(t *testing.T) {
	g := AssignmentGuard{Protected: []string{"opt5", "vtnet0"}}
	allow := AssignmentGuard{AllowCore: true, Protected: []string{"opt5", "vtnet0"}}

	for _, tc := range []struct {
		name    string
		g       AssignmentGuard
		key     string
		writes  bool
		devices []string
		refused bool
	}{
		{"core change refused", g, "wan", true, []string{"vtnet9"}, true},
		{"lan change refused", g, "lan", true, nil, true},
		{"wwan change refused", g, "wwan", true, nil, true},
		{"core change allowed by override", allow, "lan", true, nil, false},
		{"core read allowed", g, "wan", false, []string{"vtnet9"}, false},
		{"core import allowed", g, "lan", false, nil, false},
		{"protected key refused on read", g, "opt5", false, nil, true},
		{"protected key refused despite override", allow, "opt5", true, nil, true},
		{"protected device refused on read", g, "opt2", false, []string{"vtnet0"}, true},
		{"protected device refused as new device", g, "opt2", true, []string{"vlan01", "vtnet0"}, true},
		{"protected device refused on create", g, "", true, []string{"vtnet0"}, true},
		{"protected device on core refused despite override", allow, "wan", true, []string{"vtnet0"}, true},
		{"other interface allowed", g, "opt2", true, []string{"vlan01"}, false},
		{"create allowed", g, "", true, []string{"vlan01"}, false},
		{"unknown device allowed", g, "", true, []string{""}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.g.check(tc.key, tc.writes, tc.devices...)
			assert.Equal(t, tc.refused, err != nil, "err: %v", err)
		})
	}

	assert.NoError(t, AssignmentGuard{Protected: []string{""}}.check("", true, ""), "an empty entry never matches")
}

func TestAssignmentGuardRegistry(t *testing.T) {
	a, b := &api.Client{}, &api.Client{}
	RegisterAssignmentGuard(a, AssignmentGuard{AllowCore: true, Protected: []string{"opt5"}})
	g, ok := AssignmentGuardFor(a)
	assert.True(t, ok)
	assert.Equal(t, AssignmentGuard{AllowCore: true, Protected: []string{"opt5"}}, g)
	_, ok = AssignmentGuardFor(b)
	assert.False(t, ok, "an unregistered client has no guard")
}

func TestAssignmentConfigureFailsWithoutGuard(t *testing.T) {
	r := &assignmentResource{}
	var resp resource.ConfigureResponse
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: &api.Client{}}, &resp)
	assert.True(t, resp.Diagnostics.HasError())
	assert.False(t, r.configured)
}

func TestAssignmentGuardCheckTrack(t *testing.T) {
	g := AssignmentGuard{Protected: []string{"opt5"}}
	for track, refused := range map[string]bool{"": false, "opt2": false, "wan": true, "lan": true, "wwan": true, "opt5": true} {
		assert.Equal(t, refused, g.checkTrack(track) != nil, track)
	}
	allow := AssignmentGuard{AllowCore: true, Protected: []string{"opt5"}}
	for track, refused := range map[string]bool{"": false, "opt2": false, "wan": false, "lan": false, "wwan": false, "opt5": true} {
		assert.Equal(t, refused, allow.checkTrack(track) != nil, "allow_core_interfaces never unlocks a protected track target: %s", track)
	}
}

func TestValidProtectedEntry(t *testing.T) {
	for s, ok := range map[string]bool{
		"wan": true, "lan": true, "wwan": true, "opt3": true, "vtnet0": true, "igb1": true,
		"vlan0.20": true, "vlan01": true, "qinq0.3.4": true, "lagg0": true, "wg1": true,
		"vtnet0_vlan17": true, "lagg0_vlan100": true, "vtnet0_vlan": false, "vtnet0_": false,
		"WAN": false, "Lan": false, "vtnet 0": false, "": false, "opt": false, "vtnet": false,
		"vlan0.": false, "LAN_MGMT": false, "0vtnet": false, "vtnet0,vtnet1": false,
	} {
		assert.Equal(t, ok, ValidProtectedEntry(s), "%q", s)
	}
}

func assignmentSchemaFor(t *testing.T) (*assignmentResource, resource.SchemaResponse) {
	t.Helper()
	r := &assignmentResource{}
	var sr resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sr)
	require.False(t, sr.Diagnostics.HasError())
	return r, sr
}

// modifyPlan runs ModifyPlan; a nil model is a null plan or state.
func modifyPlan(t *testing.T, g AssignmentGuard, configured bool, state, plan *assignmentResourceModel) resource.ModifyPlanResponse {
	t.Helper()
	ctx := context.Background()
	r, sr := assignmentSchemaFor(t)
	r.guard, r.configured = g, configured

	typ := sr.Schema.Type().TerraformType(ctx)
	st := tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(typ, nil)}
	pl := tfsdk.Plan{Schema: sr.Schema, Raw: tftypes.NewValue(typ, nil)}
	if state != nil {
		require.False(t, st.Set(ctx, state).HasError())
	}
	if plan != nil {
		require.False(t, pl.Set(ctx, plan).HasError())
	}
	resp := resource.ModifyPlanResponse{Plan: pl}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{State: st, Plan: pl}, &resp)
	return resp
}

func TestAssignmentModifyPlanGuard(t *testing.T) {
	g := AssignmentGuard{Protected: []string{"opt5", "vtnet0"}}
	allow := AssignmentGuard{AllowCore: true}
	ptr := func(m assignmentResourceModel) *assignmentResourceModel { return &m }

	wan := assignmentModel("wan", "vtnet9")
	wanChanged := wan
	wanChanged.Description = types.StringValue("changed")
	opt3 := assignmentModel("opt3", "vlan01")
	opt3Locked := opt3
	opt3Locked.Lock = types.BoolValue(true)
	newOne := assignmentModel("", "vlan01")
	newOne.Id = types.StringUnknown()
	newProtected := newOne
	newProtected.Device = types.StringValue("vtnet0")
	newUnknownDevice := newOne
	newUnknownDevice.Device = types.StringUnknown()
	opt3TrackWan := opt3
	opt3TrackWan.IPv6TrackInterface = types.StringValue("wan")
	relinkProtected := opt3
	relinkProtected.Device = types.StringValue("vtnet0")

	for _, tc := range []struct {
		name        string
		g           AssignmentGuard
		configured  bool
		state, plan *assignmentResourceModel
		errSummary  string
	}{
		{"core change refused", g, true, ptr(wan), ptr(wanChanged), "Interface assignment refused"},
		{"core change with override", allow, true, ptr(wan), ptr(wanChanged), ""},
		{"core no-op plan allowed", g, true, ptr(wan), ptr(wan), ""},
		{"core destroy refused", g, true, ptr(wan), nil, "Interface assignment refused"},
		{"core destroy with override", allow, true, ptr(wan), nil, ""},
		{"protected key no-op refused", g, true, ptr(assignmentModel("opt5", "vlan02")), ptr(assignmentModel("opt5", "vlan02")), "Interface assignment refused"},
		{"protected device create refused", g, true, nil, ptr(newProtected), "Interface assignment refused"},
		{"relink to protected device refused", g, true, ptr(opt3), ptr(relinkProtected), "Interface assignment refused"},
		{"create allowed", g, true, nil, ptr(newOne), ""},
		{"create with unknown device left to apply", g, true, nil, ptr(newUnknownDevice), ""},
		{"locked destroy refused", g, true, ptr(opt3Locked), nil, "Interface assignment locked"},
		{"unlocked destroy allowed", g, true, ptr(opt3), nil, ""},
		{"unconfigured provider skips", AssignmentGuard{}, false, ptr(wan), nil, ""},
		{"tracking wan refused", g, true, ptr(opt3), ptr(opt3TrackWan), "Interface assignment refused"},
		{"tracking wan with override", allow, true, ptr(opt3), ptr(opt3TrackWan), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := modifyPlan(t, tc.g, tc.configured, tc.state, tc.plan)
			if tc.errSummary == "" {
				assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
				return
			}
			require.True(t, resp.Diagnostics.HasError())
			assert.Equal(t, tc.errSummary, resp.Diagnostics.Errors()[0].Summary())
		})
	}
}

// The apply-time checks run before any API call, so a nil client never panics.
func TestAssignmentApplyGuardRefusesBeforeAPI(t *testing.T) {
	ctx := context.Background()
	r, sr := assignmentSchemaFor(t)
	r.guard = AssignmentGuard{Protected: []string{"vtnet0"}}

	st := tfsdk.State{Schema: sr.Schema}
	require.False(t, st.Set(ctx, assignmentModel("lan", "vtnet1")).HasError())
	var del resource.DeleteResponse
	r.Delete(ctx, resource.DeleteRequest{State: st}, &del)
	require.True(t, del.Diagnostics.HasError())
	assert.Contains(t, del.Diagnostics.Errors()[0].Detail(), "allow_core_interfaces")

	changed := assignmentModel("lan", "vtnet1")
	changed.Description = types.StringValue("changed")
	pl := tfsdk.Plan{Schema: sr.Schema}
	require.False(t, pl.Set(ctx, changed).HasError())
	upd := resource.UpdateResponse{State: st}
	r.Update(ctx, resource.UpdateRequest{State: st, Plan: pl}, &upd)
	require.True(t, upd.Diagnostics.HasError())

	created := assignmentModel("", "vtnet0")
	created.Id = types.StringUnknown()
	require.False(t, pl.Set(ctx, created).HasError())
	cr := resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema}}
	r.Create(ctx, resource.CreateRequest{Plan: pl}, &cr)
	require.True(t, cr.Diagnostics.HasError())
	assert.Contains(t, cr.Diagnostics.Errors()[0].Detail(), "protected_interfaces")

	var rd resource.ReadResponse
	protected := assignmentModel("opt2", "vtnet0")
	require.False(t, st.Set(ctx, protected).HasError())
	r.Read(ctx, resource.ReadRequest{State: st}, &rd)
	require.True(t, rd.Diagnostics.HasError(), "a protected device is refused on refresh")
}

func TestAssignmentImportValidation(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		id      string
		g       AssignmentGuard
		refused bool
	}{
		{"opt3", AssignmentGuard{}, false},
		{"opt12", AssignmentGuard{}, false},
		{"wan", AssignmentGuard{}, false},
		{"lan", AssignmentGuard{}, false},
		{"opt5", AssignmentGuard{Protected: []string{"opt5"}}, true},
		{"0a1b2c3d-0000-4000-8000-000000000001", AssignmentGuard{}, true},
		{"LAN", AssignmentGuard{}, true},
		{"vtnet0", AssignmentGuard{}, true},
		{"opt", AssignmentGuard{}, true},
		{"opt3 ", AssignmentGuard{}, true},
		{"", AssignmentGuard{}, true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			r, sr := assignmentSchemaFor(t)
			r.guard = tc.g
			resp := resource.ImportStateResponse{State: tfsdk.State{
				Schema: sr.Schema,
				Raw:    tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil),
			}}
			r.ImportState(ctx, resource.ImportStateRequest{ID: tc.id}, &resp)
			assert.Equal(t, tc.refused, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		})
	}
}

func TestAssignmentValidateConfig(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		edit    func(m *assignmentResourceModel)
		errPath string
	}{
		{"valid static with track", func(m *assignmentResourceModel) {}, ""},
		{"static without address", func(m *assignmentResourceModel) { m.IPv4Address = types.StringValue("") }, "ipv4_address"},
		{"address without static", func(m *assignmentResourceModel) { m.IPv4Type = types.StringValue("dhcp") }, "ipv4_address"},
		{"static v6 without address", func(m *assignmentResourceModel) {
			m.IPv6Type = types.StringValue("staticv6")
			m.IPv6TrackInterface = types.StringValue("")
		}, "ipv6_address"},
		{"v6 address without static", func(m *assignmentResourceModel) { m.IPv6Address = types.StringValue("2001:db8::1/64") }, "ipv6_address"},
		{"track interface without track type", func(m *assignmentResourceModel) { m.IPv6Type = types.StringValue("slaac") }, "ipv6_track_interface"},
		{"unknown type skips", func(m *assignmentResourceModel) {
			m.IPv4Type = types.StringUnknown()
			m.IPv4Address = types.StringValue("")
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, sr := assignmentSchemaFor(t)
			m := assignmentModel("opt1", "vlan01")
			m.Id = types.StringNull()
			tc.edit(&m)
			cfg := tfsdk.Config{Schema: sr.Schema}
			st := tfsdk.State{Schema: sr.Schema}
			require.False(t, st.Set(ctx, m).HasError())
			cfg.Raw = st.Raw
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: cfg}, &resp)
			if tc.errPath == "" {
				assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
				return
			}
			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), tc.errPath)
		})
	}
}
