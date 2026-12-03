package syslog

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/syslog"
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

func TestDestinationSchema(t *testing.T) {
	s := destinationResourceSchema()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(destinationResourceModel{})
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
func TestDestinationSchemaKeepsLiveValues(t *testing.T) {
	for name, a := range destinationResourceSchema().Attributes {
		if !a.IsOptional() {
			continue
		}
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

func TestDestinationModelRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		model destinationResourceModel
	}{
		{
			name: "all fields, multi-valued sets",
			model: destinationResourceModel{
				Enabled:     types.BoolValue(true),
				Transport:   types.StringValue("tcp4"),
				Level:       stringSet("err", "info", "warn"),
				Facility:    stringSet("daemon", "local0"),
				Program:     stringSet("filterlog", "unbound"),
				Hostname:    types.StringValue("victorialogs.example.net"),
				Certificate: types.StringValue("0a1b2c3d-0000-4000-8000-000000000001"),
				Port:        types.Int64Value(9428),
				Rfc5424:     types.BoolValue(true),
				Suppress:    types.BoolValue(true),
				Description: types.StringValue("central logs"),
			},
		},
		{
			name: "empty sets",
			model: destinationResourceModel{
				Enabled:     types.BoolValue(false),
				Transport:   types.StringValue("udp4"),
				Level:       stringSet(),
				Facility:    stringSet(),
				Program:     stringSet(),
				Hostname:    types.StringValue("192.0.2.1"),
				Certificate: types.StringValue(""),
				Port:        types.Int64Value(514),
				Rfc5424:     types.BoolValue(false),
				Suppress:    types.BoolValue(false),
				Description: types.StringValue(""),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := tt.model
			st := convertDestinationSchemaToStruct(&model)

			back := convertDestinationStructToSchema(st)
			assert.True(t, model.Level.Equal(back.Level), "level: %v != %v", model.Level, back.Level)
			assert.True(t, model.Facility.Equal(back.Facility), "facility")
			assert.True(t, model.Program.Equal(back.Program), "program")
			back.Level, back.Facility, back.Program = model.Level, model.Facility, model.Program
			back.Id = model.Id
			assert.Equal(t, &model, back)
		})
	}
}

// OPNsense returns a multi-select as a map of keys with a selected flag. Every
// selected key must reach the model; the library once kept a single one.
func TestDestinationMultiValuedLevelRoundTrip(t *testing.T) {
	body := `{
		"enabled": "1",
		"transport": {"udp4": {"value": "UDP(4)", "selected": 0}, "tcp4": {"value": "TCP(4)", "selected": 1}},
		"level": {
			"debug":  {"value": "debug",     "selected": 0},
			"info":   {"value": "info",      "selected": 1},
			"notice": {"value": "notice",    "selected": 1},
			"warn":   {"value": "warn",      "selected": 1},
			"err":    {"value": "error",     "selected": 1},
			"crit":   {"value": "critical",  "selected": 0}
		},
		"facility": {},
		"program": {},
		"hostname": "192.0.2.1",
		"certificate": {"": {"value": "None", "selected": 1}},
		"port": "514",
		"rfc5424": "0",
		"suppress": "1",
		"description": ""
	}`
	var live syslog.Destination
	require.NoError(t, json.Unmarshal([]byte(body), &live))

	model := convertDestinationStructToSchema(&live)
	assert.True(t, stringSet("err", "info", "notice", "warn").Equal(model.Level), "level: %v", model.Level)
	assert.True(t, model.Suppress.ValueBool())

	// The write payload carries all selected levels, sorted, comma-separated.
	sent, err := json.Marshal(convertDestinationSchemaToStruct(model))
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(sent, &payload))
	assert.Equal(t, "err,info,notice,warn", payload["level"])
	assert.Equal(t, "1", payload["suppress"])
}
