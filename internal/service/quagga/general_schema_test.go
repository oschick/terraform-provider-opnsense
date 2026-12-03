package quagga

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertSchemaMatchesModel checks that the schema is valid and that its
// attributes are exactly the tfsdk fields of the model.
func assertSchemaMatchesModel(t *testing.T, s schema.Schema, model any) {
	t.Helper()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields []string
	rt := reflect.TypeOf(model)
	for i := 0; i < rt.NumField(); i++ {
		if tag := rt.Field(i).Tag.Get("tfsdk"); tag != "" {
			fields = append(fields, tag)
		}
	}
	var attrs []string
	for name := range s.Attributes {
		attrs = append(attrs, name)
	}
	sort.Strings(fields)
	sort.Strings(attrs)
	assert.Equal(t, fields, attrs)
}

func TestGeneralSchema(t *testing.T) {
	assertSchemaMatchesModel(t, generalResourceSchema(), generalResourceModel{})
}

func TestGeneralModelRoundTrip(t *testing.T) {
	model := &generalResourceModel{
		Enabled:      types.BoolValue(true),
		Profile:      types.StringValue("datacenter"),
		EnableCarp:   types.BoolValue(true),
		EnableSyslog: types.BoolValue(true),
		EnableSNMP:   types.BoolValue(false),
		SyslogLevel:  types.StringValue("informational"),
		FWRules:      types.BoolValue(true),
	}

	api, err := convertGeneralSchemaToStruct(model)
	require.NoError(t, err)
	assert.Equal(t, "1", api.Enabled)
	assert.Equal(t, "datacenter", api.Profile.String())
	assert.Equal(t, "0", api.EnableSNMP)

	back, err := convertGeneralStructToSchema(api)
	require.NoError(t, err)
	assert.Equal(t, model, back)
}
