package quagga

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStaticRouteSchema(t *testing.T) {
	assertSchemaMatchesModel(t, staticRouteResourceSchema(), staticRouteResourceModel{})
}

func TestStaticRouteModelRoundTrip(t *testing.T) {
	model := &staticRouteResourceModel{
		Enabled:       types.BoolValue(true),
		Network:       types.StringValue("10.20.0.0/16"),
		Gateway:       types.StringValue("192.0.2.254"),
		InterfaceName: types.StringValue("lan"),
		BFD:           types.BoolValue(true),
	}

	st, err := convertStaticRouteSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, "10.20.0.0/16", st.Network)
	assert.Equal(t, "1", st.BFD)

	back, err := convertStaticRouteStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}
