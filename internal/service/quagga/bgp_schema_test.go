package quagga

import (
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBgpSchema(t *testing.T) {
	assertSchemaMatchesModel(t, bgpResourceSchema(), bgpResourceModel{})
}

func TestBgpModelRoundTrip(t *testing.T) {
	model := &bgpResourceModel{
		Enabled:            types.BoolValue(true),
		ASNumber:           types.StringValue("65000"),
		Distance:           types.Int64Value(20),
		RouterID:           types.StringValue("10.0.0.1"),
		Graceful:           types.BoolValue(true),
		NetworkImportCheck: types.BoolValue(false),
		EnforceFirstAS:     types.BoolValue(true),
		LogNeighborChanges: types.BoolValue(true),
		Networks:           tools.StringSliceToSet([]string{"10.0.0.0/24", "10.1.0.0/24"}),
		BestPath:           tools.StringSliceToSet([]string{"as-path-multipath-relax"}),
		MaximumPaths:       types.Int64Value(4),
		MaximumPathsIBGP:   types.Int64Value(2),
	}

	st, err := convertBGPSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, "65000", st.ASNumber)
	assert.Equal(t, "20", st.Distance)
	assert.Equal(t, api.SelectedMapList{"10.0.0.0/24", "10.1.0.0/24"}, st.Networks)

	back, err := convertBGPStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}

func TestBgpModelRoundTripUnsetDistance(t *testing.T) {
	model := &bgpResourceModel{
		Enabled:            types.BoolValue(false),
		ASNumber:           types.StringValue("65551"),
		Distance:           types.Int64Value(-1),
		RouterID:           types.StringValue(""),
		Graceful:           types.BoolValue(false),
		NetworkImportCheck: types.BoolValue(false),
		EnforceFirstAS:     types.BoolValue(false),
		LogNeighborChanges: types.BoolValue(false),
		Networks:           tools.StringSliceToSet(nil),
		BestPath:           tools.StringSliceToSet(nil),
		MaximumPaths:       types.Int64Value(-1),
		MaximumPathsIBGP:   types.Int64Value(-1),
	}

	st, err := convertBGPSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, "", st.Distance, "-1 is sent as empty")

	back, err := convertBGPStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}
