package ids

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/ids"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testID = "0a1b2c3d-0000-4000-8000-0000000000a1"

// fakeCore is an httptest stand-in for core's IDS API: one stored policy, returned with core's
// {key: {value, selected}} option maps, and the installable rulesets with their enabled flag and download state.
type fakeCore struct {
	mu           sync.Mutex
	policy       map[string]any
	noop         bool            // writes answer "saved" without storing
	metadata     map[string]bool // when set, the content keys core offers (from the downloaded rules)
	rulesets     map[string]*ids.Ruleset
	downloadFail map[string]bool
	updateStatus string // updateRules reply; "OK" unless a test sets it
	posts        []map[string]any
	paths        []string
}

var optionKeys = map[string]bool{"action": true, "rulesets": true, "content": true, "new_action": true}

func newFake(t *testing.T, enabled ...string) (*fakeCore, opnsense.Client) {
	t.Helper()
	f := &fakeCore{rulesets: map[string]*ids.Ruleset{}, downloadFail: map[string]bool{}, updateStatus: "OK"}
	for _, name := range []string{"botcc.rules", "emerging-scan.rules", "emerging-dns.rules", "opnsense.test.rules"} {
		f.rulesets[name] = &ids.Ruleset{Filename: name, Enabled: "0"}
	}
	for _, name := range enabled {
		f.rulesets[name].Enabled, f.rulesets[name].ModifiedLocal = "1", "2026/12/01 3:00"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.mu.Lock()
		defer f.mu.Unlock()
		p := r.URL.EscapedPath()
		f.paths = append(f.paths, r.Method+" "+p)
		parts := strings.Split(strings.TrimPrefix(p, "/api/ids/"), "/")
		switch {
		case parts[0] == "service" && parts[1] == "reconfigure":
			_, _ = io.WriteString(w, `{"status":"OK"}`)
		case parts[0] == "service" && parts[1] == "updateRules":
			if f.updateStatus != "OK" {
				_ = json.NewEncoder(w).Encode(map[string]string{"status": f.updateStatus})
				return
			}
			for name, rs := range f.rulesets {
				switch {
				case rs.Enabled != "1":
					rs.ModifiedLocal = ""
				case !f.downloadFail[name]:
					rs.ModifiedLocal = "2026/12/18 3:04"
				}
			}
			_, _ = io.WriteString(w, `{"status":"OK\n\n"}`)
		case parts[1] == "listRulesets":
			var rows []any
			for _, rs := range f.rulesets {
				var mod any
				if rs.ModifiedLocal != "" {
					mod = rs.ModifiedLocal
				}
				rows = append(rows, map[string]any{"filename": rs.Filename, "enabled": rs.Enabled, "modified_local": mod})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"total": len(rows), "rows": rows})
		case parts[1] == "toggleRuleset":
			status := parts[3]
			for _, name := range strings.Split(parts[2], ",") {
				if rs, ok := f.rulesets[name]; ok {
					rs.Enabled = parts[3]
				} else {
					status = "error"
				}
			}
			_, _ = io.WriteString(w, `{"status":"`+status+`"}`)
		case parts[1] == "addPolicy" || parts[1] == "setPolicy":
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			f.posts = append(f.posts, wrapped["policy"])
			if content, _ := wrapped["policy"]["content"].(string); f.metadata != nil && content != "" {
				for _, key := range strings.Split(content, ",") {
					if !f.metadata[key] {
						_, _ = io.WriteString(w, `{"result":"failed","validations":{"policy.content":"Policy rule not found."}}`)
						return
					}
				}
			}
			if !f.noop {
				f.policy = wrapped["policy"]
			}
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testID+`"}`)
		case parts[1] == "getPolicy":
			if f.policy == nil {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			out := map[string]any{}
			for k, v := range f.policy {
				if optionKeys[k] {
					sel := map[string]any{}
					for _, key := range strings.Split(v.(string), ",") {
						if key != "" {
							sel[key] = map[string]any{"value": "x", "selected": 1}
						}
					}
					out[k] = sel
				} else {
					out[k] = v
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"policy": out})
		case parts[1] == "delPolicy":
			f.policy = nil
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			t.Errorf("unexpected request %s", p)
		}
	}))
	t.Cleanup(srv.Close)
	return f, opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)}))
}

func (f *fakeCore) enabled() []string {
	var out []string
	for name, rs := range f.rulesets {
		if rs.Enabled == "1" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func setOf(v ...string) types.Set { return tools.StringSliceToSet(v) }

func policyModel() policyResourceModel {
	return policyResourceModel{
		Enabled: types.BoolValue(true), Prio: types.Int64Value(0),
		Classtype: setOf("domain-c2", "trojan-activity"), NewAction: types.StringValue("alert"),
		Description: types.StringValue("high severity alerts"), Id: types.StringValue(testID),
	}
}

func runCreate[M any](t *testing.T, r resource.Resource, s schema.Schema, model *M) *resource.CreateResponse {
	t.Helper()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(context.Background(), model).HasError())
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	return resp
}

func runUpdate[M any](t *testing.T, r resource.Resource, s schema.Schema, prior, planned *M) *resource.UpdateResponse {
	t.Helper()
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(context.Background(), planned).HasError())
	require.False(t, state.Set(context.Background(), prior).HasError())
	resp := &resource.UpdateResponse{State: state}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: state}, resp)
	return resp
}

func runDelete[M any](t *testing.T, r resource.Resource, s schema.Schema, prior *M) *resource.DeleteResponse {
	t.Helper()
	state := tfsdk.State{Schema: s}
	require.False(t, state.Set(context.Background(), prior).HasError())
	resp := &resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, resp)
	return resp
}

func newPolicy(client opnsense.Client) *policyResource {
	return &policyResource{client: client}
}

func newRulesets(client opnsense.Client) *rulesetsResource {
	return &rulesetsResource{client: client}
}

func TestSchemaShape(t *testing.T) {
	for name, s := range map[string]schema.Schema{"policy": policyResourceSchema(), "rulesets": rulesetsResourceSchema()} {
		require.False(t, s.ValidateImplementation(context.Background()).HasError(), name)
	}
}

func TestPolicyModelRoundTrips(t *testing.T) {
	m := policyModel()
	sent := convertPolicySchemaToStruct(&m)
	assert.ElementsMatch(t, []string{"classtype.trojan-activity", "classtype.domain-c2"}, []string(sent.Content))
	assert.Empty(t, sent.Action, "the action filter is always written empty")
	assert.Empty(t, sent.Rulesets, "rulesets are always written empty: all enabled rulesets")
	assert.Equal(t, &m, convertPolicyStructToSchema(sent, testID))

	m.Classtype = setOf()
	assert.Equal(t, &m, convertPolicyStructToSchema(convertPolicySchemaToStruct(&m), testID), "no filter reads back as an empty set")
}

func TestPolicyReadShowsUnmanagedFilters(t *testing.T) {
	got := convertPolicyStructToSchema(&ids.Policy{
		Enabled: "1", Prio: "0", NewAction: "alert",
		Content:  api.SelectedMapList{"classtype.trojan-activity", "signature_severity.Major"},
		Action:   api.SelectedMapList{"drop"},
		Rulesets: api.SelectedMapList{testID},
	}, testID)
	assert.ElementsMatch(t, []string{"trojan-activity", "signature_severity.Major", "action.drop", "rulesets." + testID},
		tools.SetToStringSlice(got.Classtype))

	attr := policyResourceSchema().Attributes["classtype"].(schema.SetAttribute)
	for v, wantErr := range map[string]bool{"trojan-activity": false, "web_app": false, "action.drop": true, "a,b": true, "": true} {
		resp := &validator.SetResponse{}
		for _, val := range attr.Validators {
			val.ValidateSet(context.Background(), validator.SetRequest{Path: path.Root("classtype"), ConfigValue: setOfRaw(v)}, resp)
		}
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "%q", v)
	}
}

// setOfRaw keeps "" in the set, which StringSliceToSet would drop.
func setOfRaw(v string) types.Set {
	s, _ := types.SetValueFrom(context.Background(), types.StringType, []string{v})
	return s
}

func TestPolicyCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	core, client := newFake(t)
	r := newPolicy(client)
	s := policyResourceSchema()

	m := policyModel()
	m.Id = types.StringUnknown()
	resp := runCreate(t, r, s, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got policyResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, policyModel(), got)
	assert.Equal(t, map[string]any{
		"enabled": "1", "prio": "0", "action": "", "rulesets": "", "new_action": "alert",
		"content": "classtype.domain-c2,classtype.trojan-activity", "description": "high severity alerts",
	}, core.posts[0])
	assert.Contains(t, core.paths, "POST /api/ids/service/reconfigure")

	planned := got
	planned.Prio, planned.Classtype, planned.NewAction = types.Int64Value(1), setOf(), types.StringValue("disable")
	uresp := runUpdate(t, r, s, &got, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/ids/settings/setPolicy/"+testID)
	assert.Equal(t, "", core.posts[1]["content"], "no filter goes out empty")
	assert.Equal(t, "disable", core.posts[1]["new_action"])

	dresp := runDelete(t, r, s, &planned)
	require.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/ids/settings/delPolicy/"+testID)
	assert.Equal(t, "POST /api/ids/service/reconfigure", core.paths[len(core.paths)-1])
}

func TestPolicyUpdateClearsUnmanagedFilters(t *testing.T) {
	core, client := newFake(t)
	core.policy = map[string]any{"enabled": "1", "prio": "0", "action": "drop", "rulesets": testID,
		"content": "classtype.trojan-activity", "new_action": "alert", "description": "high severity alerts"}

	prior := policyModel()
	state := tfsdk.State{Schema: policyResourceSchema()}
	require.False(t, state.Set(context.Background(), &prior).HasError())
	rresp := &resource.ReadResponse{State: state}
	newPolicy(client).Read(context.Background(), resource.ReadRequest{State: state}, rresp)
	require.False(t, rresp.Diagnostics.HasError(), "%v", rresp.Diagnostics)
	var read policyResourceModel
	require.False(t, rresp.State.Get(context.Background(), &read).HasError())
	assert.ElementsMatch(t, []string{"trojan-activity", "action.drop", "rulesets." + testID}, tools.SetToStringSlice(read.Classtype))

	planned := policyModel()
	planned.Classtype = setOf("trojan-activity")
	uresp := runUpdate(t, newPolicy(client), policyResourceSchema(), &read, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "", core.policy["action"])
	assert.Equal(t, "", core.policy["rulesets"])
}

func TestPolicyReadBackMismatchNamesFieldsOnly(t *testing.T) {
	core, client := newFake(t)
	core.policy = map[string]any{"enabled": "1", "prio": "0", "action": "", "rulesets": "",
		"content": "", "new_action": "alert", "description": "old"}
	core.noop = true
	prior := policyModel()
	planned := policyModel()
	planned.Description = types.StringValue("secret-ish value")
	resp := runUpdate(t, newPolicy(client), policyResourceSchema(), &prior, &planned)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "content, description")
	assert.NotContains(t, detail, "secret-ish value")
}

func TestPolicyReadNotFoundRemovesResource(t *testing.T) {
	_, client := newFake(t)
	state := tfsdk.State{Schema: policyResourceSchema()}
	m := policyModel()
	require.False(t, state.Set(context.Background(), &m).HasError())
	resp := &resource.ReadResponse{State: state}
	newPolicy(client).Read(context.Background(), resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())
}

func TestPolicyImportRequiresUUID(t *testing.T) {
	s := policyResourceSchema()
	for id, wantErr := range map[string]bool{"": true, "policy": true, testID: false} {
		resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}}
		newPolicyResource().(resource.ResourceWithImportState).ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "%q", id)
	}
}

func rulesetsModel(v ...string) rulesetsResourceModel {
	return rulesetsResourceModel{Enabled: setOf(v...), Id: types.StringValue(rulesetsID)}
}

func TestRulesetsCreateMakesTheSetAuthoritativeAndDownloads(t *testing.T) {
	core, client := newFake(t, "opnsense.test.rules", "emerging-scan.rules")
	m := rulesetsModel("botcc.rules", "emerging-scan.rules")
	m.Id = types.StringUnknown()
	resp := runCreate(t, newRulesets(client), rulesetsResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	assert.Equal(t, []string{"botcc.rules", "emerging-scan.rules"}, core.enabled())
	assert.Contains(t, core.paths, "POST /api/ids/settings/toggleRuleset/botcc.rules/1", "only the missing ruleset is enabled")
	assert.Contains(t, core.paths, "POST /api/ids/settings/toggleRuleset/opnsense.test.rules/0", "every other enabled ruleset is disabled")
	assert.Contains(t, core.paths, "POST /api/ids/service/updateRules")
	assert.NotContains(t, core.paths, "POST /api/ids/service/reconfigure")
	var got rulesetsResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, rulesetsModel("botcc.rules", "emerging-scan.rules"), got)
}

func TestRulesetsUnknownNameChangesNothing(t *testing.T) {
	core, client := newFake(t, "emerging-scan.rules")
	m := rulesetsModel("botcc.rules", "nope.rules")
	resp := runCreate(t, newRulesets(client), rulesetsResourceSchema(), &m)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "nope.rules")
	assert.Equal(t, []string{"GET /api/ids/settings/listRulesets"}, core.paths)
	assert.True(t, resp.State.Raw.IsNull(), "nothing changed, nothing tracked")
}

func readRulesets(t *testing.T, client opnsense.Client, prior rulesetsResourceModel) rulesetsResourceModel {
	t.Helper()
	state := tfsdk.State{Schema: rulesetsResourceSchema()}
	require.False(t, state.Set(context.Background(), &prior).HasError())
	resp := &resource.ReadResponse{State: state}
	newRulesets(client).Read(context.Background(), resource.ReadRequest{State: state}, resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got rulesetsResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	return got
}

func TestRulesetsFailedDownloadWarnsAndKeepsState(t *testing.T) {
	core, client := newFake(t)
	core.downloadFail["emerging-dns.rules"] = true
	m := rulesetsModel("botcc.rules", "emerging-dns.rules")
	resp := runCreate(t, newRulesets(client), rulesetsResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "a failed download must not taint: %v", resp.Diagnostics)
	require.Len(t, resp.Diagnostics.Warnings(), 1)
	detail := resp.Diagnostics.Warnings()[0].Detail()
	assert.Contains(t, detail, "emerging-dns.rules")
	assert.NotContains(t, detail, "botcc.rules")
	var got rulesetsResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, m, got, "the toggles are saved, so state takes the plan")
}

func TestRulesetsReadLeavesOutMissingFilesSoTheNextUpdateRetries(t *testing.T) {
	core, client := newFake(t, "botcc.rules")
	core.downloadFail["emerging-dns.rules"] = true
	prior, planned := rulesetsModel("botcc.rules"), rulesetsModel("botcc.rules", "emerging-dns.rules")
	resp := runUpdate(t, newRulesets(client), rulesetsResourceSchema(), &prior, &planned)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	require.Len(t, resp.Diagnostics.Warnings(), 1)

	read := readRulesets(t, client, planned)
	assert.Equal(t, rulesetsModel("botcc.rules"), read, "a ruleset without a file is not in effect")

	core.downloadFail = map[string]bool{}
	core.paths = nil
	resp = runUpdate(t, newRulesets(client), rulesetsResourceSchema(), &read, &planned)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Empty(t, resp.Diagnostics.Warnings())
	assert.Contains(t, core.paths, "POST /api/ids/service/updateRules", "the retry runs the download again")
	assert.Equal(t, planned, readRulesets(t, client, planned))
}

func TestRulesetsUpdateFailureIsAWarning(t *testing.T) {
	core, client := newFake(t)
	core.updateStatus = ""
	m := rulesetsModel("botcc.rules")
	resp := runCreate(t, newRulesets(client), rulesetsResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	require.Len(t, resp.Diagnostics.Warnings(), 1)
	assert.Contains(t, resp.Diagnostics.Warnings()[0].Detail(), "lock")
	assert.False(t, resp.State.Raw.IsNull())
}

func TestRulesetsUpdateAndRead(t *testing.T) {
	core, client := newFake(t, "botcc.rules")
	prior, planned := rulesetsModel("botcc.rules"), rulesetsModel("emerging-dns.rules")
	resp := runUpdate(t, newRulesets(client), rulesetsResourceSchema(), &prior, &planned)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, []string{"emerging-dns.rules"}, core.enabled())

	core.rulesets["botcc.rules"].Enabled, core.rulesets["botcc.rules"].ModifiedLocal = "1", "2026/12/18 4:00" // enabled outside Terraform
	state := tfsdk.State{Schema: rulesetsResourceSchema()}
	require.False(t, state.Set(context.Background(), &planned).HasError())
	rresp := &resource.ReadResponse{State: state}
	newRulesets(client).Read(context.Background(), resource.ReadRequest{State: state}, rresp)
	require.False(t, rresp.Diagnostics.HasError(), "%v", rresp.Diagnostics)
	var got rulesetsResourceModel
	require.False(t, rresp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, rulesetsModel("botcc.rules", "emerging-dns.rules"), got, "read returns the live enabled set")
}

func TestRulesetsDeleteDisablesTheSetAndRemovesTheFiles(t *testing.T) {
	core, client := newFake(t, "botcc.rules", "emerging-scan.rules")
	core.rulesets["opnsense.test.rules"].Enabled = "0"
	m := rulesetsModel("botcc.rules", "emerging-scan.rules", "emerging-dns.rules")
	resp := runDelete(t, newRulesets(client), rulesetsResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Empty(t, core.enabled())
	assert.Contains(t, core.paths, "POST /api/ids/settings/toggleRuleset/botcc.rules,emerging-scan.rules/0",
		"only the rulesets still enabled are disabled")
	assert.Equal(t, "POST /api/ids/service/updateRules", core.paths[len(core.paths)-1])
	assert.Equal(t, "", core.rulesets["botcc.rules"].ModifiedLocal)
}

func TestRulesetsFilenameValidator(t *testing.T) {
	attr := rulesetsResourceSchema().Attributes["enabled"].(schema.SetAttribute)
	for v, wantErr := range map[string]bool{"emerging-scan.rules": false, "botcc.portgrouped.rules": false, "threatview_CS_c2.rules": false,
		"a,b.rules": true, "../x.rules": true, "a b.rules": true} {
		resp := &validator.SetResponse{}
		for _, val := range attr.Validators {
			val.ValidateSet(context.Background(), validator.SetRequest{Path: path.Root("enabled"), ConfigValue: setOfRaw(v)}, resp)
		}
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "%q", v)
	}
}

func TestPolicyUnknownClasstypeErrorHints(t *testing.T) {
	core, client := newFake(t)
	core.metadata = map[string]bool{"classtype.trojan-activity": true}
	m := policyModel()
	m.Id = types.StringUnknown()
	resp := runCreate(t, newPolicy(client), policyResourceSchema(), &m)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "Policy rule not found")
	assert.Contains(t, detail, "enabled, downloaded rules")
}
