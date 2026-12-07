package settings

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type postCall struct {
	endpoint string
	body     map[string]any
}

type fakeTransport struct {
	getBody  string
	getErr   error
	posts    []postCall
	postResp map[string]string // endpoint -> response body
	postErr  map[string]error
}

func (f *fakeTransport) get(_ context.Context, _ string) (json.RawMessage, error) {
	return json.RawMessage(f.getBody), f.getErr
}

func (f *fakeTransport) post(_ context.Context, endpoint string, body map[string]any) (json.RawMessage, error) {
	f.posts = append(f.posts, postCall{endpoint, body})
	if err := f.postErr[endpoint]; err != nil {
		return nil, err
	}
	if resp, ok := f.postResp[endpoint]; ok {
		return json.RawMessage(resp), nil
	}
	return json.RawMessage(`{"status":"ok"}`), nil
}

const mdnsLive = `{"mdnsrepeater":{
  "enabled":"1",
  "interfaces":{"lan":{"value":"LAN","selected":1},"opt3":{"value":"IoT","selected":1},"opt8":{"value":"Guest","selected":0},"wan":{"value":"WAN","selected":0}},
  "nested":{"deep":"x"}
}}`

func newFake(live string) *fakeTransport {
	return &fakeTransport{
		getBody:  live,
		postResp: map[string]string{"mdnsrepeater/settings/set": `{"result":"saved"}`},
	}
}

func TestListCompareAsSets(t *testing.T) {
	tr := newFake(mdnsLive)
	vals := map[string]string{"interfaces": "opt3,lan", "enabled": "1"}

	drifted, err := planDrift(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater", vals)
	require.NoError(t, err)
	assert.Empty(t, drifted, "an order-only difference is no diff")

	drifted, err = planDrift(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"interfaces": "lan,opt8"})
	require.NoError(t, err)
	assert.Equal(t, []drift{{"interfaces", "lan,opt3", "lan,opt8", true}}, drifted)
}

func TestReadKeepsConfiguredStringWhenEqualElseLive(t *testing.T) {
	tr := newFake(mdnsLive)
	got, err := readValues(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"interfaces": "opt3,lan", "enabled": "0"})
	require.NoError(t, err)
	assert.Equal(t, "opt3,lan", got["interfaces"], "configured order kept when sets are equal")
	assert.Equal(t, "1", got["enabled"], "live value when different")
}

func TestParseLiveCollapse(t *testing.T) {
	tests := map[string]struct {
		raw      string
		isList   bool
		selected []string
		scalar   string
	}{
		"option map in stored order": {`{"b":{"value":"B","selected":"1"},"a":{"value":"A","selected":1},"c":{"value":"C","selected":0}}`, true, []string{"b", "a"}, ""},
		"json array of options":      {`[{"value":"x","selected":0},{"value":"y","selected":1},{"value":"z","selected":1}]`, true, []string{"1", "2"}, ""},
		"empty option map":           {`{}`, true, []string{}, ""},
		"string":                     {`"hello"`, false, nil, "hello"},
		"number":                     {`5`, false, nil, "5"},
		"null":                       {`null`, false, nil, ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			v, err := parseLive(json.RawMessage(tc.raw))
			require.NoError(t, err)
			assert.Equal(t, tc.isList, v.isList)
			assert.Equal(t, tc.selected, v.selected)
			assert.Equal(t, tc.scalar, v.scalar)
		})
	}
	_, err := parseLive(json.RawMessage(`{"deep":"x"}`))
	assert.Error(t, err, "a container is not a field")
}

func TestBuildPayloadNestsDottedKeys(t *testing.T) {
	got, err := buildPayload("m", map[string]string{"enabled": "1", "general.a": "x", "general.b": "y"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"m": map[string]any{
		"enabled": "1",
		"general": map[string]any{"a": "x", "b": "y"},
	}}, got)

	_, err = buildPayload("m", map[string]string{"a": "1", "a.b": "2"})
	assert.Error(t, err)
}

func TestNestedDottedKeyRead(t *testing.T) {
	tr := newFake(mdnsLive)
	drifted, err := planDrift(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"nested.deep": "y"})
	require.NoError(t, err)
	assert.Equal(t, []drift{{"nested.deep", "x", "y", false}}, drifted)
}

func TestUnknownKeyErrorsBeforePost(t *testing.T) {
	tr := newFake(mdnsLive)
	err := writeValues(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"enabled": "0", "nope": "1"}, []string{"mdnsrepeater/service/reconfigure"}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nope")
	assert.Empty(t, tr.posts)
}

func TestEqualValuesNoPostNoApply(t *testing.T) {
	tr := newFake(mdnsLive)
	err := writeValues(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"enabled": "1", "interfaces": "opt3,lan"}, []string{"mdnsrepeater/service/reconfigure"}, false)
	require.NoError(t, err)
	assert.Empty(t, tr.posts)
}

func TestPartialWriteSendsOnlyDifferingKeysThenApplies(t *testing.T) {
	tr := newFake(mdnsLive)
	err := writeValues(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"enabled": "1", "interfaces": "lan,opt8"},
		[]string{"mdnsrepeater/service/reconfigure", "mdnsrepeater/service/status"}, false)
	require.NoError(t, err)
	require.Len(t, tr.posts, 3)
	assert.Equal(t, "mdnsrepeater/settings/set", tr.posts[0].endpoint)
	assert.Equal(t, map[string]any{"mdnsrepeater": map[string]any{"interfaces": "lan,opt8"}}, tr.posts[0].body)
	assert.Equal(t, "mdnsrepeater/service/reconfigure", tr.posts[1].endpoint)
	assert.Equal(t, "mdnsrepeater/service/status", tr.posts[2].endpoint)
}

func TestSetFailedErrorsWithoutApply(t *testing.T) {
	tr := newFake(mdnsLive)
	tr.postResp["mdnsrepeater/settings/set"] = `{"result":"failed","validations":{"mdnsrepeater.interfaces":"bad"}}`
	err := writeValues(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"enabled": "0"}, []string{"mdnsrepeater/service/reconfigure"}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mdnsrepeater.interfaces")
	require.Len(t, tr.posts, 1)
}

func TestWriteWithoutApplyEndpointsPostsOnlySet(t *testing.T) {
	for name, apply := range map[string][]string{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			tr := newFake(mdnsLive)
			err := writeValues(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
				map[string]string{"enabled": "0"}, apply, false)
			require.NoError(t, err)
			require.Len(t, tr.posts, 1)
			assert.Equal(t, "mdnsrepeater/settings/set", tr.posts[0].endpoint)
		})
	}
}

func TestCheckSetResult(t *testing.T) {
	for body, want := range map[string]string{
		`{"result":"saved"}`: "",
		// core/firmware answers with a status instead of a result.
		`{"status":"ok"}`: "",
		`{"status":"failure","status_msg":["bad mirror"]}`: "bad mirror",
		`{"status":"failure"}`:                             "did not save",
		`{"result":"failed","validations":{"a.b":"nope"}}`: "a.b",
		`{}`: "did not save",
	} {
		err := checkSetResult(json.RawMessage(body))
		if want == "" {
			assert.NoError(t, err, body)
			continue
		}
		require.Error(t, err, body)
		assert.Contains(t, err.Error(), want, body)
	}
}

func TestCheckApplyResult(t *testing.T) {
	for body, ok := range map[string]bool{
		`{"status":"ok"}`:         true,
		`{"status":"OK"}`:         true,
		`{"result":"ok"}`:         true,
		`{"result":"done"}`:       true,
		`{"status":"failed"}`:     false,
		`{"result":"Failed"}`:     false,
		`{"result":"some error"}`: false,
		`{}`:                      false,
		`<html>`:                  false,
	} {
		err := checkApplyResult(json.RawMessage(body))
		assert.Equal(t, ok, err == nil, body)
		if err != nil {
			assert.Contains(t, err.Error(), body)
		}
	}
}

func TestPathAndApplyPatterns(t *testing.T) {
	tests := []struct {
		name  string
		match func(string) bool
		in    string
		want  bool
	}{
		{"path ok", pathPattern.MatchString, "mdnsrepeater/settings", true},
		{"path digits underscore", pathPattern.MatchString, "a_1/b_2", true},
		{"path leading slash", pathPattern.MatchString, "/mdnsrepeater/settings", false},
		{"path three parts", pathPattern.MatchString, "a/b/c", false},
		{"path traversal", pathPattern.MatchString, "a/../b", false},
		{"path uppercase", pathPattern.MatchString, "a/B", false},
		{"path query", pathPattern.MatchString, "a/b?x=1", false},
		{"apply ok", applyPattern.MatchString, "mdnsrepeater/service/reconfigure", true},
		{"apply two parts", applyPattern.MatchString, "a/b", false},
		{"apply four parts", applyPattern.MatchString, "a/b/c/d", false},
		{"apply uppercase", applyPattern.MatchString, "a/b/reconfigureAll", false},
		{"apply trailing slash", applyPattern.MatchString, "a/b/c/", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.match(tc.in))
		})
	}
}

func updateFixture(t *testing.T, tr *fakeTransport, priorEnabled, planEnabled string, priorApplied bool) (*settingsResource, resource.UpdateRequest, tfsdk.State) {
	t.Helper()
	ctx := context.Background()
	r := &settingsResource{tr: tr}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	sch := schemaResp.Schema

	model := func(enabled string, applied bool) settingsResourceModel {
		vals, diags := types.MapValueFrom(ctx, types.StringType, map[string]string{"enabled": enabled})
		require.False(t, diags.HasError())
		apply, diags := types.ListValueFrom(ctx, types.StringType, []string{"mdnsrepeater/service/reconfigure"})
		require.False(t, diags.HasError())
		return settingsResourceModel{
			Id: types.StringValue("mdnsrepeater/settings"), Path: types.StringValue("mdnsrepeater/settings"),
			ModelKey: types.StringValue("mdnsrepeater"), Values: vals, Apply: apply, Applied: types.BoolValue(applied),
		}
	}
	prior := tfsdk.State{Schema: sch}
	require.False(t, prior.Set(ctx, model(priorEnabled, priorApplied)).HasError())
	plan := tfsdk.Plan{Schema: sch}
	require.False(t, plan.Set(ctx, model(planEnabled, true)).HasError())
	return r, resource.UpdateRequest{Plan: plan, State: prior}, prior
}

func appliedOf(t *testing.T, st tfsdk.State) (enabled string, applied bool) {
	t.Helper()
	var m settingsResourceModel
	require.False(t, st.Get(context.Background(), &m).HasError())
	var vals map[string]string
	require.False(t, m.Values.ElementsAs(context.Background(), &vals, false).HasError())
	return vals["enabled"], m.Applied.ValueBool()
}

func TestApplyFailureLeavesAppliedFalse(t *testing.T) {
	ctx := context.Background()
	tr := newFake(mdnsLive)
	tr.postErr = map[string]error{"mdnsrepeater/service/reconfigure": errors.New("boom")}
	r, req, prior := updateFixture(t, tr, "1", "0", true)

	// The framework seeds the response state with the prior state.
	resp := resource.UpdateResponse{State: tfsdk.State{Schema: req.State.Schema, Raw: prior.Raw.Copy()}}
	r.Update(ctx, req, &resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "boom")
	enabled, applied := appliedOf(t, resp.State)
	assert.Equal(t, "0", enabled, "the saved values are kept")
	assert.False(t, applied)
}

func TestSetFailureKeepsPriorState(t *testing.T) {
	ctx := context.Background()
	tr := newFake(mdnsLive)
	tr.postResp["mdnsrepeater/settings/set"] = `{"result":"failed"}`
	r, req, prior := updateFixture(t, tr, "1", "0", true)

	resp := resource.UpdateResponse{State: tfsdk.State{Schema: req.State.Schema, Raw: prior.Raw.Copy()}}
	r.Update(ctx, req, &resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.True(t, resp.State.Raw.Equal(prior.Raw), "prior state kept")
}

func TestPendingApplyRetriedWithoutPost(t *testing.T) {
	ctx := context.Background()
	tr := newFake(mdnsLive) // live enabled = 1, equal to the plan
	r, req, prior := updateFixture(t, tr, "1", "1", false)

	resp := resource.UpdateResponse{State: tfsdk.State{Schema: req.State.Schema, Raw: prior.Raw.Copy()}}
	r.Update(ctx, req, &resp)

	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	require.Len(t, tr.posts, 1)
	assert.Equal(t, "mdnsrepeater/service/reconfigure", tr.posts[0].endpoint, "no set POST")
	_, applied := appliedOf(t, resp.State)
	assert.True(t, applied)
}

func TestModifyPlanWarnsPerDriftedKey(t *testing.T) {
	ctx := context.Background()
	r := &settingsResource{tr: newFake(mdnsLive)}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)

	vals, _ := types.MapValueFrom(ctx, types.StringType, map[string]string{"enabled": "0", "interfaces": "opt3,lan"})
	plan := tfsdk.Plan{Schema: schemaResp.Schema}
	require.False(t, plan.Set(ctx, settingsResourceModel{
		Id: types.StringUnknown(), Path: types.StringValue("mdnsrepeater/settings"),
		ModelKey: types.StringValue("mdnsrepeater"), Values: vals, Apply: types.ListNull(types.StringType), Applied: types.BoolUnknown(),
	}).HasError())

	resp := resource.ModifyPlanResponse{Plan: plan}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: plan}, &resp)

	require.False(t, resp.Diagnostics.HasError())
	require.Equal(t, 1, resp.Diagnostics.WarningsCount())
	detail := resp.Diagnostics.Warnings()[0].Detail()
	assert.Contains(t, detail, `"enabled"`)
	assert.NotContains(t, detail, `"1"`, "keys only, never live values")
	assert.NotContains(t, detail, `"0"`, "keys only, never planned values")
}

func TestCreateApplyFailureWarnsAndLeavesAppliedFalse(t *testing.T) {
	ctx := context.Background()
	tr := newFake(mdnsLive)
	tr.postErr = map[string]error{"mdnsrepeater/service/reconfigure": errors.New("boom")}
	r, req, _ := updateFixture(t, tr, "1", "0", true)

	plan := req.Plan
	var m settingsResourceModel
	require.False(t, plan.Get(ctx, &m).HasError())
	m.Applied = types.BoolUnknown()
	m.Id = types.StringUnknown()
	require.False(t, plan.Set(ctx, m).HasError())

	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Schema.Type().TerraformType(ctx), nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "an error would taint the resource")
	require.Equal(t, 1, resp.Diagnostics.WarningsCount())
	assert.Contains(t, resp.Diagnostics.Warnings()[0].Detail(), "boom")
	enabled, applied := appliedOf(t, resp.State)
	assert.Equal(t, "0", enabled)
	assert.False(t, applied)
}

func TestValidateApply(t *testing.T) {
	tests := []struct {
		path, endpoint string
		ok             bool
	}{
		{"mdnsrepeater/settings", "mdnsrepeater/service/reconfigure", true},
		{"mdnsrepeater/settings", "mdnsrepeater/service/restart", true},
		{"mdnsrepeater/settings", "mdnsrepeater/service/reload", true},
		{"mdnsrepeater/settings", "core/system/reboot", false},
		{"mdnsrepeater/settings", "core/firmware/update", false},
		{"mdnsrepeater/settings", "mdnsrepeater/service/stop", false},
		{"mdnsrepeater/settings", "other/service/reconfigure", false},
		{"mdnsrepeater/settings", "mdnsrepeater/service", false},
	}
	for _, tc := range tests {
		t.Run(tc.endpoint, func(t *testing.T) {
			assert.Equal(t, tc.ok, validateApply(tc.path, tc.endpoint) == nil)
		})
	}
}

func TestWriteOnlyKeyReadingBackEmptyErrorsWithoutApply(t *testing.T) {
	// The fake keeps answering the same live model, so the written key reads
	// back empty the way a write-only field does.
	tr := newFake(`{"m":{"secret":"","enabled":"1"}}`)
	err := writeValues(context.Background(), tr, "mdnsrepeater/settings", "m",
		map[string]string{"secret": "x"}, []string{"mdnsrepeater/service/reconfigure"}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "secret")
	assert.Contains(t, err.Error(), "write-only")
	require.Len(t, tr.posts, 1, "no apply")

	// An empty configured value that is also empty live is no drift.
	tr = newFake(`{"m":{"secret":""}}`)
	require.NoError(t, writeValues(context.Background(), tr, "mdnsrepeater/settings", "m",
		map[string]string{"secret": ""}, nil, false))
	assert.Empty(t, tr.posts)
}

func TestListValuesPostedNormalised(t *testing.T) {
	tr := newFake(mdnsLive)
	require.NoError(t, writeValues(context.Background(), tr, "mdnsrepeater/settings", "mdnsrepeater",
		map[string]string{"interfaces": " lan , opt8,,"}, nil, false))
	assert.Equal(t, map[string]any{"mdnsrepeater": map[string]any{"interfaces": "lan,opt8"}}, tr.posts[0].body)
}
