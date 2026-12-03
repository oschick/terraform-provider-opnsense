package monit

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

func stringSet(values ...string) types.Set {
	elems := make([]types.String, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	set, _ := types.SetValueFrom(context.Background(), types.StringType, elems)
	return set
}

func assertSchemaMatchesModel(t *testing.T, s schema.Schema, model any) {
	t.Helper()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(model)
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

// Optional and Computed attributes keep the live value: no static default,
// exactly one plan modifier (UseStateForUnknown).
func assertKeepsLiveValues(t *testing.T, s schema.Schema) {
	t.Helper()
	for name, a := range s.Attributes {
		if !a.IsOptional() {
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

func TestServiceSchema(t *testing.T) {
	assertSchemaMatchesModel(t, serviceResourceSchema(), serviceResourceModel{})
	assertKeepsLiveValues(t, serviceResourceSchema())
}

func TestTestSchema(t *testing.T) {
	assertSchemaMatchesModel(t, testResourceSchema(), testResourceModel{})
	assertKeepsLiveValues(t, testResourceSchema())
}

func TestServiceModelRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		model serviceResourceModel
	}{
		{
			name: "process with tests and dependencies",
			model: serviceResourceModel{
				Enabled:      types.BoolValue(true),
				Name:         types.StringValue("unbound"),
				Description:  types.StringValue("resolver"),
				Type:         types.StringValue("process"),
				Pidfile:      types.StringValue("/var/run/unbound.pid"),
				Match:        types.StringValue(""),
				Path:         types.StringValue(""),
				Timeout:      types.Int64Value(300),
				Starttimeout: types.Int64Value(30),
				Address:      types.StringValue(""),
				Interface:    types.StringValue(""),
				Start:        types.StringValue("/usr/sbin/service unbound start"),
				Stop:         types.StringValue("/usr/sbin/service unbound stop"),
				Tests:        stringSet("11111111-0000-4000-8000-000000000001", "11111111-0000-4000-8000-000000000002"),
				Depends:      stringSet("22222222-0000-4000-8000-000000000001"),
				Polltime:     types.StringValue("*/5"),
			},
		},
		{
			name: "empty sets",
			model: serviceResourceModel{
				Enabled:      types.BoolValue(false),
				Name:         types.StringValue("canary"),
				Description:  types.StringValue(""),
				Type:         types.StringValue("custom"),
				Pidfile:      types.StringValue(""),
				Match:        types.StringValue(""),
				Path:         types.StringValue(""),
				Timeout:      types.Int64Value(300),
				Starttimeout: types.Int64Value(30),
				Address:      types.StringValue(""),
				Interface:    types.StringValue(""),
				Start:        types.StringValue(""),
				Stop:         types.StringValue(""),
				Tests:        stringSet(),
				Depends:      stringSet(),
				Polltime:     types.StringValue(""),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := tt.model
			back := convertServiceStructToSchema(convertServiceSchemaToStruct(&model))
			assert.True(t, model.Tests.Equal(back.Tests), "tests: %v != %v", model.Tests, back.Tests)
			assert.True(t, model.Depends.Equal(back.Depends), "depends")
			back.Tests, back.Depends = model.Tests, model.Depends
			assert.Equal(t, &model, back)
		})
	}
}

func TestTestModelRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		model testResourceModel
	}{
		{
			name: "exec action with path",
			model: testResourceModel{
				Name:      types.StringValue("restart on ping"),
				Type:      types.StringValue("NetworkPing"),
				Condition: types.StringValue("failed ping"),
				Action:    types.StringValue("exec"),
				Path:      types.StringValue("/usr/local/bin/notify"),
			},
		},
		{
			name: "no path",
			model: testResourceModel{
				Name:      types.StringValue("iac_canary"),
				Type:      types.StringValue("Custom"),
				Condition: types.StringValue("failed host 192.0.2.1 port 80"),
				Action:    types.StringValue("alert"),
				Path:      types.StringValue(""),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := tt.model
			back := convertTestStructToSchema(convertTestSchemaToStruct(&model))
			assert.Equal(t, &model, back)
		})
	}
}
