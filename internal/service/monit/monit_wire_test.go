package monit

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/monit"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testModel(condition, typ types.String) *testResourceModel {
	return &testResourceModel{
		Name:      types.StringValue("t"),
		Type:      typ,
		Condition: condition,
		Action:    types.StringValue("alert"),
		Path:      types.StringValue(""),
		Id:        types.StringValue("11111111-0000-4000-8000-000000000001"),
	}
}

func planType(t *testing.T, state, plan *testResourceModel) types.String {
	t.Helper()
	ctx := context.Background()
	s := testResourceSchema()
	req := planmodifier.StringRequest{
		State:      tfsdk.State{Schema: s},
		Plan:       tfsdk.Plan{Schema: s},
		StateValue: types.StringNull(),
		PlanValue:  types.StringUnknown(),
	}
	if state != nil {
		require.False(t, req.State.Set(ctx, state).HasError())
		req.StateValue = state.Type
	} else {
	}
	require.False(t, req.Plan.Set(ctx, plan).HasError())
	resp := &planmodifier.StringResponse{PlanValue: types.StringUnknown()}
	typeFollowsCondition{}.PlanModifyString(ctx, req, resp)
	require.False(t, resp.Diagnostics.HasError())
	return resp.PlanValue
}

func TestTestTypePlan(t *testing.T) {
	ping, other := types.StringValue("failed ping"), types.StringValue("failed host 192.0.2.1 port 80")
	tests := []struct {
		name        string
		state, plan *testResourceModel
		unknown     bool
	}{
		{"create is unknown", nil, testModel(ping, types.StringUnknown()), true},
		{"unchanged condition keeps the type", testModel(ping, types.StringValue("NetworkPing")), testModel(ping, types.StringUnknown()), false},
		{"changed condition is unknown", testModel(ping, types.StringValue("NetworkPing")), testModel(other, types.StringUnknown()), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := planType(t, tt.state, tt.plan)
			assert.Equal(t, tt.unknown, got.IsUnknown())
			if !tt.unknown {
				assert.Equal(t, "NetworkPing", got.ValueString())
			}
		})
	}
}

func TestTestTypePayload(t *testing.T) {
	for _, tt := range []struct {
		name string
		typ  types.String
		want string
	}{
		{"create sends Custom", types.StringUnknown(), "Custom"},
		{"null sends Custom", types.StringNull(), "Custom"},
		{"update sends the stored type", types.StringValue("NetworkPing"), "NetworkPing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sent, err := json.Marshal(convertTestSchemaToStruct(testModel(types.StringValue("failed ping"), tt.typ)))
			require.NoError(t, err)
			var payload map[string]any
			require.NoError(t, json.Unmarshal(sent, &payload))
			assert.Equal(t, tt.want, payload["type"])
		})
	}
}

// A GET returns tests and depends as selected maps; a write sends them as
// comma-separated UUIDs. Both directions must keep every UUID.
func TestServiceTestsDependsWireRoundTrip(t *testing.T) {
	a, b, c := "11111111-0000-4000-8000-000000000001", "11111111-0000-4000-8000-000000000002", "22222222-0000-4000-8000-000000000001"
	tests := []struct {
		name           string
		tests, depends []string
		wantTests      string
		wantDepends    string
	}{
		{"multi-valued", []string{b, a}, []string{c}, a + "," + b, c},
		{"empty sets", nil, nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := serviceResourceModel{
				Enabled: types.BoolValue(true), Name: types.StringValue("s"), Type: types.StringValue("custom"),
				Timeout: types.Int64Value(300), Starttimeout: types.Int64Value(30),
				Tests: stringSet(tt.tests...), Depends: stringSet(tt.depends...),
			}
			sent, err := json.Marshal(convertServiceSchemaToStruct(&model))
			require.NoError(t, err)
			var payload map[string]any
			require.NoError(t, json.Unmarshal(sent, &payload))
			assert.Equal(t, tt.wantTests, payload["tests"])
			assert.Equal(t, tt.wantDepends, payload["depends"])

			// The response side, in OPNsense's selected-map form.
			selected := func(ids ...string) string {
				m := map[string]any{"99999999-0000-4000-8000-000000000009": map[string]any{"value": "other", "selected": 0}}
				for _, id := range ids {
					m[id] = map[string]any{"value": "x", "selected": 1}
				}
				out, _ := json.Marshal(m)
				return string(out)
			}
			body := `{"enabled":"1","name":"s","type":{"custom":{"value":"Custom","selected":1}},"timeout":"300","starttimeout":"30",` +
				`"tests":` + selected(tt.tests...) + `,"depends":` + selected(tt.depends...) + `}`
			var live monit.Service
			require.NoError(t, json.Unmarshal([]byte(body), &live))
			back := convertServiceStructToSchema(&live)
			assert.True(t, model.Tests.Equal(back.Tests), "tests: %v != %v", model.Tests, back.Tests)
			assert.True(t, model.Depends.Equal(back.Depends), "depends: %v != %v", model.Depends, back.Depends)
		})
	}
}
