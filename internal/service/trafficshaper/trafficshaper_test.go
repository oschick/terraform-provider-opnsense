package trafficshaper

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testID     = "0a1b2c3d-0000-4000-8000-0000000000a1"
	testPipeID = "0a1b2c3d-0000-4000-8000-0000000000b2"
)

func pipeModel() pipeResourceModel {
	return pipeResourceModel{
		Number: types.Int64Value(7), Enabled: types.BoolValue(true), Bandwidth: types.Int64Value(500),
		BandwidthMetric: types.StringValue("Mbit"), Queue: types.Int64Value(50), Mask: types.StringValue("src-ip"),
		Buckets: types.Int64Value(64), Scheduler: types.StringValue("fq_codel"), CodelEnable: types.BoolValue(true),
		CodelTarget: types.Int64Value(5), CodelInterval: types.Int64Value(100), CodelEcnEnable: types.BoolValue(true),
		PieEnable: types.BoolValue(false), FqcodelQuantum: types.Int64Value(1514), FqcodelLimit: types.Int64Value(10240),
		FqcodelFlows: types.Int64Value(1024), Delay: types.Int64Value(20), Description: types.StringValue("wan down"),
		Id: types.StringValue(testID),
	}
}

// pipeMinimal has every optional integer unset, as the server returns it.
func pipeMinimal() pipeResourceModel {
	return pipeResourceModel{
		Number: types.Int64Value(7), Enabled: types.BoolValue(true), Bandwidth: types.Int64Value(1),
		BandwidthMetric: types.StringValue("Kbit"), Queue: types.Int64Null(), Mask: types.StringValue("none"),
		Buckets: types.Int64Null(), Scheduler: types.StringValue(""), CodelEnable: types.BoolValue(false),
		CodelTarget: types.Int64Null(), CodelInterval: types.Int64Null(), CodelEcnEnable: types.BoolValue(false),
		PieEnable: types.BoolValue(false), FqcodelQuantum: types.Int64Null(), FqcodelLimit: types.Int64Null(),
		FqcodelFlows: types.Int64Null(), Delay: types.Int64Null(), Description: types.StringValue("min"),
		Id: types.StringValue(testID),
	}
}

func queueModel() queueResourceModel {
	return queueResourceModel{
		Number: types.Int64Value(3), Enabled: types.BoolValue(true), Pipe: types.StringValue(testPipeID),
		Weight: types.Int64Value(80), Mask: types.StringValue("dst-ip6"), Buckets: types.Int64Value(32),
		CodelEnable: types.BoolValue(false), CodelTarget: types.Int64Value(5), CodelInterval: types.Int64Value(100),
		CodelEcnEnable: types.BoolValue(true), PieEnable: types.BoolValue(true), Description: types.StringValue("voice"),
		Id: types.StringValue(testID),
	}
}

func ruleModel() ruleResourceModel {
	return ruleResourceModel{
		Enabled: types.BoolValue(true), Sequence: types.Int64Value(10), Interface: types.StringValue("wan"),
		Proto: types.StringValue("tcp"), Source: tools.StringSliceToSet([]string{"192.0.2.10/32", "198.51.100.0/24"}),
		SourceNot: types.BoolValue(true), SrcPort: types.StringValue("1024-65535"),
		Destination: tools.StringSliceToSet([]string{"any"}), DestinationNot: types.BoolValue(false),
		DstPort: types.StringValue("443"), Direction: types.StringValue("in"), Target: types.StringValue(testPipeID),
		Description: types.StringValue("bulk"), Id: types.StringValue(testID),
	}
}

func TestPipeModelRoundTrips(t *testing.T) {
	for name, m := range map[string]pipeResourceModel{"all fields": pipeModel(), "unset optionals": pipeMinimal()} {
		assert.Equal(t, &m, convertPipeStructToSchema(convertPipeSchemaToStruct(&m), testID), name)
	}
}

func TestQueueModelRoundTrips(t *testing.T) {
	m := queueModel()
	assert.Equal(t, testPipeID, convertQueueSchemaToStruct(&m).Pipe.String(), "the pipe relation goes out as the UUID")
	assert.Equal(t, &m, convertQueueStructToSchema(convertQueueSchemaToStruct(&m), testID))
	m.Buckets, m.CodelTarget, m.CodelInterval = types.Int64Null(), types.Int64Null(), types.Int64Null()
	assert.Equal(t, &m, convertQueueStructToSchema(convertQueueSchemaToStruct(&m), testID))
}

func TestRuleModelRoundTrips(t *testing.T) {
	m := ruleModel()
	sent := convertRuleSchemaToStruct(&m)
	assert.ElementsMatch(t, []string{"192.0.2.10/32", "198.51.100.0/24"}, []string(sent.Source), "the set goes out as a list")
	assert.Equal(t, testPipeID, sent.Target.String(), "the target relation goes out as the UUID")
	assert.Equal(t, &m, convertRuleStructToSchema(sent, testID))
	m.Direction = types.StringValue("") // both directions
	assert.Equal(t, &m, convertRuleStructToSchema(convertRuleSchemaToStruct(&m), testID))
}

// TestDefaultsMatchCoreXML pins every static default to the values core's TrafficShaper.xml (stable/26.7) declares.
func TestDefaultsMatchCoreXML(t *testing.T) {
	ctx := context.Background()
	// Attribute -> XML <Default> and the line it is on.
	pipeXML := map[string]any{
		"enabled":          true,   // pipes.pipe.enabled, line 15
		"bandwidth_metric": "Kbit", // bandwidthMetric, line 25
		"mask":             "none", // mask, line 41
		"codel_enable":     false,  // line 66
		"codel_ecn_enable": false,  // line 87
		"pie_enable":       false,  // line 91
		"scheduler":        "",     // lines 55-64 declare no <Default>: the blank option is Weighted Fair Queueing
	}
	queueXML := map[string]any{
		"enabled":          true,       // queues.queue.enabled, line 134
		"weight":           int64(100), // line 151
		"mask":             "none",     // line 157
		"codel_enable":     false,      // line 172
		"codel_ecn_enable": false,      // line 193
		"pie_enable":       false,      // line 197
	}
	ruleXML := map[string]any{
		"enabled":         true,            // rules.rule.enabled, line 217
		"proto":           "ip",            // line 243
		"source":          []string{"any"}, // line 267
		"source_not":      false,           // line 271
		"src_port":        "any",           // line 278
		"destination":     []string{"any"}, // line 282
		"destination_not": false,           // line 286
		"dst_port":        "any",           // line 293
		"direction":       "",              // lines 321-327 declare no <Default>: both directions
	}
	for name, tt := range map[string]struct {
		s    schema.Schema
		want map[string]any
	}{"pipe": {pipeResourceSchema(), pipeXML}, "queue": {queueResourceSchema(), queueXML}, "rule": {ruleResourceSchema(), ruleXML}} {
		got := map[string]any{}
		for attr, a := range tt.s.Attributes {
			switch a := a.(type) {
			case schema.BoolAttribute:
				if a.Default != nil {
					resp := &defaults.BoolResponse{}
					a.Default.DefaultBool(ctx, defaults.BoolRequest{}, resp)
					got[attr] = resp.PlanValue.ValueBool()
				}
			case schema.StringAttribute:
				if a.Default != nil {
					resp := &defaults.StringResponse{}
					a.Default.DefaultString(ctx, defaults.StringRequest{}, resp)
					got[attr] = resp.PlanValue.ValueString()
				}
			case schema.SetAttribute:
				if a.Default != nil {
					resp := &defaults.SetResponse{}
					a.Default.DefaultSet(ctx, defaults.SetRequest{}, resp)
					got[attr] = tools.SetToStringSlice(resp.PlanValue)
				}
			case schema.Int64Attribute:
				if a.Default != nil {
					resp := &defaults.Int64Response{}
					a.Default.DefaultInt64(ctx, defaults.Int64Request{}, resp)
					got[attr] = resp.PlanValue.ValueInt64()
				}
			}
		}
		assert.Equal(t, tt.want, got, name)
	}
}

func TestSchemaShape(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		s        schema.Schema
		required []string
	}{
		"pipe":  {pipeResourceSchema(), []string{"bandwidth", "description"}},
		"queue": {queueResourceSchema(), []string{"pipe", "description"}},
		"rule":  {ruleResourceSchema(), []string{"interface", "sequence", "target", "description"}},
	} {
		require.False(t, tt.s.ValidateImplementation(ctx).HasError(), name)
		var required []string
		for attr, a := range tt.s.Attributes {
			if a.IsRequired() {
				required = append(required, attr)
			}
		}
		assert.ElementsMatch(t, tt.required, required, name)
		if num, ok := tt.s.Attributes["number"].(schema.Int64Attribute); ok { // rules have no number
			assert.True(t, num.IsComputed() && !num.IsOptional() && !num.IsRequired(), "%s.number is computed only", name)
		}
	}
}

func TestPipeRelationValidator(t *testing.T) {
	ctx := context.Background()
	pipeAttr := queueResourceSchema().Attributes["pipe"].(schema.StringAttribute)
	assert.False(t, validate(ctx, pipeAttr.Validators, testPipeID))
	assert.True(t, validate(ctx, pipeAttr.Validators, "wan"), "the relation takes the UUID, not the description")
	assert.True(t, validate(ctx, pipeAttr.Validators, ""))
	resp := &validator.StringResponse{}
	uuidValue{}.ValidateString(ctx, validator.StringRequest{ConfigValue: types.StringUnknown()}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "a pipe id known only after apply passes")
}

func TestRuleNetworkValidator(t *testing.T) {
	ctx := context.Background()
	set := ruleResourceSchema().Attributes["source"].(schema.SetAttribute)
	check := func(v string) bool { // reports whether the entry is rejected
		resp := &validator.SetResponse{}
		elems := []attr.Value{types.StringValue(v)}
		for _, val := range set.Validators {
			val.ValidateSet(ctx, validator.SetRequest{Path: path.Root("source"), ConfigValue: types.SetValueMust(types.StringType, elems)}, resp)
		}
		return resp.Diagnostics.HasError()
	}
	for _, ok := range []string{"any", "192.0.2.10/32", "10.0.0.0/8", "2001:db8::/32", "2001:db8::1/128"} {
		assert.False(t, check(ok), ok)
	}
	for _, bad := range []string{"", "lan_hosts", "LAN", "192.0.2.10", "192.0.2.010/32", "2001:DB8::/32", "2001:0db8::/32", "192.0.2.10/33", "Any"} {
		assert.True(t, check(bad), "%q", bad)
	}
	checkSet := func(elems ...string) bool {
		var vals []attr.Value
		for _, e := range elems {
			vals = append(vals, types.StringValue(e))
		}
		resp := &validator.SetResponse{}
		for _, val := range set.Validators {
			val.ValidateSet(ctx, validator.SetRequest{Path: path.Root("source"), ConfigValue: types.SetValueMust(types.StringType, vals)}, resp)
		}
		return resp.Diagnostics.HasError()
	}
	assert.True(t, checkSet("any", "10.0.0.0/8"), "any next to a network")
	assert.True(t, checkSet(), "an empty set")
	assert.False(t, checkSet("10.0.0.0/8", "192.0.2.1/32"))
	resp := &validator.StringResponse{}
	networkValue{}.ValidateString(ctx, validator.StringRequest{ConfigValue: types.StringUnknown()}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "a value known only after apply passes")
}

func TestRuleSequenceBounds(t *testing.T) {
	ctx := context.Background()
	seq := ruleResourceSchema().Attributes["sequence"].(schema.Int64Attribute).Validators
	for v, bad := range map[int64]bool{0: true, 1: false, 1000000: false, 1000001: true} {
		resp := &validator.Int64Response{}
		for _, val := range seq {
			val.ValidateInt64(ctx, validator.Int64Request{Path: path.Root("sequence"), ConfigValue: types.Int64Value(v)}, resp)
		}
		assert.Equal(t, bad, resp.Diagnostics.HasError(), "%d", v)
	}
}

func validate(ctx context.Context, vs []validator.String, v string) (failed bool) {
	for _, val := range vs {
		resp := &validator.StringResponse{}
		val.ValidateString(ctx, validator.StringRequest{Path: path.Root("x"), ConfigValue: types.StringValue(v)}, resp)
		failed = failed || resp.Diagnostics.HasError()
	}
	return failed
}

// fakeCore is an httptest stand-in for the traffic shaper API. Selected-map fields come back in core's
// {key: {value, selected}} form; add assigns number 7 like newPipeNumber.
type fakeCore struct {
	mu      sync.Mutex
	stored  map[string]any
	noop    bool
	failGet bool
	posts   []map[string]any
	paths   []string
}

var selectedKeys = map[string]bool{
	"bandwidthMetric": true, "mask": true, "scheduler": true, "pipe": true,
	"interface": true, "proto": true, "direction": true, "target": true, "source": true, "destination": true,
}

func newFake(t *testing.T, wrapper string, seed map[string]any) (*fakeCore, opnsense.Client) {
	t.Helper()
	f := &fakeCore{stored: seed}
	cap := strings.ToUpper(wrapper[:1]) + wrapper[1:]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/trafficshaper/"), "/")
		switch {
		case parts[0] == "service":
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case parts[1] == "get"+cap && f.failGet:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"message":"boom"}`)
		case parts[1] == "add"+cap || parts[1] == "set"+cap:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			f.posts = append(f.posts, wrapped[wrapper])
			if !f.noop {
				f.stored = map[string]any{}
				for k, v := range wrapped[wrapper] {
					f.stored[k] = v
				}
				if parts[1] == "add"+cap {
					f.stored["number"] = "7" // overlay of addPipeAction
				}
			}
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testID+`"}`)
		case parts[1] == "get"+cap:
			if f.stored == nil {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			out := map[string]any{}
			for k, v := range f.stored {
				if selectedKeys[k] {
					sel := map[string]any{}
					for _, key := range strings.Split(v.(string), ",") { // a list is stored comma-joined
						sel[key] = map[string]any{"value": "x", "selected": 1}
					}
					out[k] = sel
				} else {
					out[k] = v
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{wrapper: out})
		case parts[1] == "del"+cap:
			f.stored = nil
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return f, opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)}))
}

func runCreate[M any](t *testing.T, r resource.Resource, s schema.Schema, model *M) *resource.CreateResponse {
	t.Helper()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(context.Background(), model).HasError())
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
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

func newPipe(client opnsense.Client) *pipeResource {
	r := newPipeResource().(*pipeResource)
	r.client = client
	return r
}

func newQueue(client opnsense.Client) *queueResource {
	r := newQueueResource().(*queueResource)
	r.client = client
	return r
}

func TestPipeCreateUpdateDeleteRoundTrip(t *testing.T) {
	ctx := context.Background()
	core, client := newFake(t, "pipe", nil)
	r := newPipe(client)
	s := pipeResourceSchema()

	// Create: number and id are unknown in the plan, the server assigns number 7.
	m := pipeModel()
	m.Number = types.Int64Unknown()
	m.Id = types.StringUnknown()
	resp := runCreate(t, r, s, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got pipeResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	want := pipeModel()
	assert.Equal(t, want, got)
	assert.Equal(t, "", core.posts[0]["number"], "create sends number empty")
	assert.Equal(t, "Mbit", core.posts[0]["bandwidthMetric"])
	assert.Equal(t, "500", core.posts[0]["bandwidth"])
	assert.Equal(t, "1", core.posts[0]["enabled"])
	assert.Contains(t, core.paths, "POST /api/trafficshaper/service/reconfigure")

	planned := want
	planned.Bandwidth = types.Int64Value(900)
	uresp := runUpdate(t, r, s, &want, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/trafficshaper/settings/setPipe/"+testID)
	assert.Equal(t, "7", core.posts[1]["number"], "update sends the number it holds")

	state := tfsdk.State{Schema: s}
	require.False(t, state.Set(ctx, &want).HasError())
	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	require.False(t, dresp.Diagnostics.HasError())
	assert.Contains(t, core.paths, "POST /api/trafficshaper/settings/delPipe/"+testID)
}

func TestPipeUnsetOptionalsStayNull(t *testing.T) {
	_, client := newFake(t, "pipe", nil)
	m := pipeMinimal()
	m.Number, m.Id = types.Int64Unknown(), types.StringUnknown()
	resp := runCreate(t, newPipe(client), pipeResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got pipeResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, pipeMinimal(), got)
}

func TestPipeRemovingOptionalIntegerResetsIt(t *testing.T) {
	core, client := newFake(t, "pipe", nil)
	r := newPipe(client)
	s := pipeResourceSchema()

	set := pipeMinimal()
	set.Delay = types.Int64Value(50)
	prior := set
	prior.Number, prior.Id = types.Int64Unknown(), types.StringUnknown()
	resp := runCreate(t, r, s, &prior)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, "50", core.posts[0]["delay"])

	planned := set
	planned.Delay = types.Int64Null() // delay removed from config
	uresp := runUpdate(t, r, s, &set, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "", core.posts[1]["delay"], "the removed attribute is sent empty")
	var got pipeResourceModel
	require.False(t, uresp.State.Get(context.Background(), &got).HasError())
	assert.True(t, got.Delay.IsNull())
}

func TestQueueCreateUpdateDeleteRoundTrip(t *testing.T) {
	ctx := context.Background()
	core, client := newFake(t, "queue", nil)
	r := newQueue(client)
	s := queueResourceSchema()

	m := queueModel()
	m.Number = types.Int64Unknown()
	m.Id = types.StringUnknown()
	resp := runCreate(t, r, s, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got queueResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	want := queueModel()
	want.Number = types.Int64Value(7)
	assert.Equal(t, want, got)
	assert.Equal(t, testPipeID, core.posts[0]["pipe"], "the pipe relation is posted as the UUID")
	assert.Equal(t, "80", core.posts[0]["weight"])

	planned := want
	planned.Weight = types.Int64Value(20)
	uresp := runUpdate(t, r, s, &want, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/trafficshaper/settings/setQueue/"+testID)

	state := tfsdk.State{Schema: s}
	require.False(t, state.Set(ctx, &want).HasError())
	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	require.False(t, dresp.Diagnostics.HasError())
	assert.Contains(t, core.paths, "POST /api/trafficshaper/settings/delQueue/"+testID)
}

func newRule(client opnsense.Client) *ruleResource {
	r := newRuleResource().(*ruleResource)
	r.client = client
	return r
}

func TestRuleCreateUpdateDeleteRoundTrip(t *testing.T) {
	ctx := context.Background()
	core, client := newFake(t, "rule", nil)
	r := newRule(client)
	s := ruleResourceSchema()

	m := ruleModel()
	m.Id = types.StringUnknown()
	resp := runCreate(t, r, s, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got ruleResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	want := ruleModel()
	assert.Equal(t, want, got)
	assert.Equal(t, testPipeID, core.posts[0]["target"], "the target is posted as the UUID")
	assert.Equal(t, "192.0.2.10/32,198.51.100.0/24", core.posts[0]["source"], "networks go out comma-joined")
	assert.Equal(t, "10", core.posts[0]["sequence"])
	assert.Equal(t, "1", core.posts[0]["source_not"])
	assert.Contains(t, core.paths, "POST /api/trafficshaper/service/reconfigure")

	planned := want
	planned.Destination = tools.StringSliceToSet([]string{"203.0.113.7/32"})
	uresp := runUpdate(t, r, s, &want, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/trafficshaper/settings/setRule/"+testID)
	assert.Equal(t, "203.0.113.7/32", core.posts[1]["destination"])

	state := tfsdk.State{Schema: s}
	require.False(t, state.Set(ctx, &want).HasError())
	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	require.False(t, dresp.Diagnostics.HasError())
	assert.Contains(t, core.paths, "POST /api/trafficshaper/settings/delRule/"+testID)
}

func TestRuleMinimalCreateReadsBackDefaults(t *testing.T) {
	core, client := newFake(t, "rule", nil)
	d := ruleModel()
	m := ruleResourceModel{ // required attributes only; the plan fills core's defaults
		Enabled: types.BoolValue(true), Sequence: d.Sequence, Interface: d.Interface, Proto: types.StringValue("ip"),
		Source: tools.StringSliceToSet([]string{"any"}), SourceNot: types.BoolValue(false), SrcPort: types.StringValue("any"),
		Destination: tools.StringSliceToSet([]string{"any"}), DestinationNot: types.BoolValue(false), DstPort: types.StringValue("any"),
		Direction: types.StringValue(""), Target: d.Target, Description: d.Description, Id: types.StringUnknown(),
	}
	resp := runCreate(t, newRule(client), ruleResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got ruleResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	m.Id = types.StringValue(testID)
	assert.Equal(t, m, got)
	assert.Equal(t, "", core.posts[0]["direction"])
	assert.Equal(t, "any", core.posts[0]["source"])
}

func TestRuleReadBackMismatchNamesFieldsOnly(t *testing.T) {
	fake, client := newFake(t, "rule", map[string]any{
		"enabled": "1", "sequence": "10", "interface": "wan", "proto": "tcp", "source": "192.0.2.10/32", "source_not": "1",
		"src_port": "1024-65535", "destination": "any", "destination_not": "0", "dst_port": "443", "direction": "in",
		"target": testPipeID, "description": "bulk",
	})
	fake.noop = true
	prior := ruleModel()
	planned := prior
	planned.Source = tools.StringSliceToSet([]string{"203.0.113.7/32"})
	planned.Description = types.StringValue("renamed")
	resp := runUpdate(t, newRule(client), ruleResourceSchema(), &prior, &planned)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "different values for: description, source;")
	assert.NotContains(t, detail, "203.0.113.7")
	assert.NotContains(t, detail, "renamed")
}

func TestCreateReadBackMismatchNamesFieldsOnlyAndKeepsID(t *testing.T) {
	// OPNsense says "saved" but stores something else.
	fake, client := newFake(t, "pipe", map[string]any{
		"number": "7", "enabled": "1", "bandwidth": "123", "bandwidthMetric": "Kbit", "mask": "none", "scheduler": "",
		"codel_enable": "0", "codel_ecn_enable": "0", "pie_enable": "0", "description": "stale",
	})
	fake.noop = true
	m := pipeMinimal()
	m.Number, m.Id = types.Int64Unknown(), types.StringUnknown()
	m.Bandwidth = types.Int64Value(900)
	resp := runCreate(t, newPipe(client), pipeResourceSchema(), &m)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "different values for: bandwidth, description;")
	assert.NotContains(t, detail, "number", "the server-assigned number is not compared")
	assert.NotContains(t, detail, "900", "values are never echoed")
	assert.NotContains(t, detail, "stale")

	var got pipeResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, testID, got.Id.ValueString(), "the created pipe stays tracked")
	assert.Equal(t, int64(123), got.Bandwidth.ValueInt64(), "state shows what is live")
}

func TestUpdateReadBackMismatchErrorsForQueueRelation(t *testing.T) {
	prior := queueModel()
	fake, client := newFake(t, "queue", map[string]any{
		"number": "3", "enabled": "1", "pipe": testPipeID, "weight": "80", "mask": "dst-ip6", "buckets": "32",
		"codel_enable": "0", "codel_target": "5", "codel_interval": "100", "codel_ecn_enable": "1", "pie_enable": "1", "description": "voice",
	})
	fake.noop = true
	planned := prior
	planned.Pipe = types.StringValue("0a1b2c3d-0000-4000-8000-0000000000c3")
	resp := runUpdate(t, newQueue(client), queueResourceSchema(), &prior, &planned)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "different values for: pipe;")
	assert.NotContains(t, detail, "0a1b2c3d")
}

func TestCreateReadBackFailureKeepsSentValues(t *testing.T) {
	fake, client := newFake(t, "queue", nil)
	fake.failGet = true
	m := queueModel()
	resp := runCreate(t, newQueue(client), queueResourceSchema(), &m)
	require.True(t, resp.Diagnostics.HasError())
	var got queueResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, m, got, "state takes what was sent and keeps the id")
}

func TestReadNotFoundRemovesResource(t *testing.T) {
	_, client := newFake(t, "pipe", nil)
	state := tfsdk.State{Schema: pipeResourceSchema()}
	m := pipeModel()
	require.False(t, state.Set(context.Background(), &m).HasError())
	resp := &resource.ReadResponse{State: state}
	newPipe(client).Read(context.Background(), resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())
}

func TestImportRequiresUUIDAndMakesNoAPICall(t *testing.T) {
	for name, tt := range map[string]struct {
		r resource.Resource // no client: any API call would panic
		s schema.Schema
	}{
		"pipe":  {newPipeResource(), pipeResourceSchema()},
		"queue": {newQueueResource(), queueResourceSchema()},
		"rule":  {newRuleResource(), ruleResourceSchema()},
	} {
		for id, wantErr := range map[string]bool{"": true, "wan": true, "not-a-uuid": true, testID: false} {
			resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: tt.s, Raw: tftypes.NewValue(tt.s.Type().TerraformType(context.Background()), nil)}}
			tt.r.(resource.ResourceWithImportState).ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
			assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "%s %q: %v", name, id, resp.Diagnostics)
			if !wantErr {
				var got types.String
				require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
				assert.Equal(t, id, got.ValueString())
			}
		}
	}
}
