package quagga

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBfdNeighborSchema(t *testing.T) {
	assertSchemaMatchesModel(t, bfdNeighborResourceSchema(), bfdNeighborResourceModel{})
}

func TestBfdNeighborModelRoundTrip(t *testing.T) {
	model := &bfdNeighborResourceModel{
		Enabled:          types.BoolValue(true),
		Description:      types.StringValue("peer"),
		Address:          types.StringValue("192.0.2.2"),
		MultiHop:         types.BoolValue(false),
		LocalAddress:     types.StringValue("192.0.2.1"),
		InterfaceName:    types.StringValue("lan"),
		DetectMultiplier: types.Int64Value(3),
		ReceiveInterval:  types.Int64Value(300),
		TransmitInterval: types.Int64Value(300),
	}

	st, err := convertBFDNeighborSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, "192.0.2.2", st.Address)
	assert.Equal(t, "lan", st.InterfaceName.String())
	assert.Equal(t, "3", st.DetectMultiplier)

	back, err := convertBFDNeighborStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}
