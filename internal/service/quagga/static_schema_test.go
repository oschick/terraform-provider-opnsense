package quagga

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStaticSchema(t *testing.T) {
	assertSchemaMatchesModel(t, staticResourceSchema(), staticResourceModel{})
}

func TestStaticModelRoundTrip(t *testing.T) {
	model := &staticResourceModel{Enabled: types.BoolValue(true)}

	st, err := convertStaticSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, "1", st.Enabled)

	back, err := convertStaticStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}
