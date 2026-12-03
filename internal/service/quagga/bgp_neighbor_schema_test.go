package quagga

import (
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/quagga"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBgpNeighborSchema(t *testing.T) {
	assertSchemaMatchesModel(t, quaggaBGPNeighborResourceSchema(), bgpNeighborResourceModel{})
}

// The new fields must be settable and must keep the live value when unset:
// Optional and Computed, no static default, UseStateForUnknown.
func TestBgpNeighborSchemaNewFieldsKeepLiveValue(t *testing.T) {
	attrs := quaggaBGPNeighborResourceSchema().Attributes
	for _, name := range []string{
		"remote_as_mode", "localas", "soft_reconfiguration_inbound",
		"removeprivateas", "allowas_in", "capabilities", "peergroup",
	} {
		a, ok := attrs[name]
		require.True(t, ok, name)
		assert.True(t, a.IsOptional(), name)
		assert.True(t, a.IsComputed(), name)

		var hasDefault bool
		var modifiers int
		switch v := a.(type) {
		case schema.StringAttribute:
			hasDefault, modifiers = v.Default != nil, len(v.PlanModifiers)
		case schema.BoolAttribute:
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

func newBgpNeighborModel(attributeUnchanged types.String) *bgpNeighborResourceModel {
	return &bgpNeighborResourceModel{
		Enabled:               types.BoolValue(true),
		Description:           types.StringValue("upstream"),
		PeerIP:                types.StringValue("192.0.2.2"),
		RemoteAS:              types.Int64Value(65100),
		Password:              types.StringValue(""),
		Weight:                types.Int64Value(-1),
		LocalIP:               types.StringValue(""),
		UpdateSource:          types.StringValue(""),
		LinkLocalInterface:    types.StringValue(""),
		NextHopSelf:           types.BoolValue(false),
		NextHopSelfAll:        types.BoolValue(false),
		MultiHop:              types.BoolValue(false),
		MultiProtocol:         types.BoolValue(false),
		RRClient:              types.BoolValue(false),
		BFD:                   types.BoolValue(true),
		KeepAlive:             types.Int64Value(60),
		HoldDown:              types.Int64Value(180),
		ConnectTimer:          types.Int64Value(-1),
		DefaultRoute:          types.BoolValue(false),
		ASOverride:            types.BoolValue(false),
		DisableConnectedCheck: types.BoolValue(false),
		AttributeUnchanged:    attributeUnchanged,
		PrefixListIn:          types.StringValue("pl-in-uuid"),
		PrefixListOut:         types.StringValue(""),
		RouteMapIn:            types.StringValue(""),
		RouteMapOut:           types.StringValue("rm-out-uuid"),

		RemoteASMode:               types.StringValue("internal"),
		LocalAS:                    types.StringValue("65010"),
		SoftReconfigurationInbound: types.BoolValue(true),
		RemovePrivateAS:            types.StringValue("all"),
		AllowASIn:                  types.StringValue("1"),
		Capabilities:               tools.StringSliceToSet([]string{"dynamic", "extended-nexthop"}),
		PeerGroup:                  types.StringValue("pg-uuid"),
	}
}

func TestBgpNeighborModelRoundTrip(t *testing.T) {
	model := newBgpNeighborModel(types.StringValue(""))

	st, err := convertBGPNeighborSchemaToStruct(model)
	require.NoError(t, err)

	assert.Equal(t, "65010", st.LocalAS)
	assert.Equal(t, api.SelectedMap("internal"), st.RemoteASMode)
	assert.Equal(t, "1", st.SoftReconfigurationInbound)
	assert.Equal(t, api.SelectedMap("all"), st.RemovePrivateAS)
	assert.Equal(t, api.SelectedMap("1"), st.AllowASIn)
	assert.Equal(t, api.SelectedMapList{"dynamic", "extended-nexthop"}, st.Capabilities)
	assert.Equal(t, api.SelectedMap("pg-uuid"), st.PeerGroup)
	assert.Equal(t, api.SelectedMapList{}, st.AttributeUnchanged, "unset attribute_unchanged is an empty list, not [\"\"]")
	assert.Empty(t, st.AttributeUnchanged)

	back, err := convertBGPNeighborStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}

func TestBgpNeighborModelRoundTripAttributeUnchangedSet(t *testing.T) {
	model := newBgpNeighborModel(types.StringValue("next-hop"))

	st, err := convertBGPNeighborSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, api.SelectedMapList{"next-hop"}, st.AttributeUnchanged)

	back, err := convertBGPNeighborStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}

func TestBgpNeighborAttributeUnchangedUnset(t *testing.T) {
	for name, v := range map[string]types.String{
		"null":    types.StringNull(),
		"unknown": types.StringUnknown(),
		"empty":   types.StringValue(""),
	} {
		t.Run(name, func(t *testing.T) {
			st, err := convertBGPNeighborSchemaToStruct(newBgpNeighborModel(v))
			require.NoError(t, err)
			assert.Equal(t, api.SelectedMapList{}, st.AttributeUnchanged)
		})
	}
}

// Live values for the new fields land in state, including when the plan
// left them unknown.
func TestBgpNeighborStructToSchemaFillsNewFields(t *testing.T) {
	m, err := convertBGPNeighborStructToSchema(&quagga.BGPNeighbor{
		LocalAS:                    "65010",
		SoftReconfigurationInbound: "1",
		Capabilities:               api.SelectedMapList{},
	})
	require.NoError(t, err)
	assert.Equal(t, "65010", m.LocalAS.ValueString())
	assert.True(t, m.SoftReconfigurationInbound.ValueBool())
	assert.False(t, m.Capabilities.IsUnknown())
	assert.False(t, m.Capabilities.IsNull())
	assert.Empty(t, m.Capabilities.Elements())
}

func TestBgpNeighborMD5PasswordSensitive(t *testing.T) {
	assert.True(t, quaggaBGPNeighborResourceSchema().Attributes["md5_password"].IsSensitive())
	assert.True(t, bgpNeighborDataSourceSchema().Attributes["md5_password"].IsSensitive())
}
