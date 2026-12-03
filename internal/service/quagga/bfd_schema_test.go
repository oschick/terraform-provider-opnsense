package quagga

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBfdSchema(t *testing.T) {
	assertSchemaMatchesModel(t, bfdResourceSchema(), bfdResourceModel{})
}

func TestBfdModelRoundTrip(t *testing.T) {
	model := &bfdResourceModel{Enabled: types.BoolValue(true)}

	st, err := convertBFDSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, "1", st.Enabled)

	back, err := convertBFDStructToSchema(st)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}
