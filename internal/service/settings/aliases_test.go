package settings

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const reconfigure = "mdnsrepeater/service/reconfigure"

// Shapes of firewall/filter/listNetworkSelectOptions: PHP encodes an empty
// items map as a JSON array.
const (
	aliasesNone    = `{"single":{"label":"x"},"aliases":{"label":"Aliases","items":[]},"networks":{"label":"Networks","items":{"any":"any"}}}`
	aliasesOther   = `{"aliases":{"label":"Aliases","items":{"bogons":"bogons"}},"networks":{"items":{"any":"any"}}}`
	aliasesPresent = `{"aliases":{"label":"Aliases","items":{"bogons":"bogons","__qfeeds_malware_ip":"__qfeeds_malware_ip"}}}`
)

// fastAliasWait makes the settle wait and the deadline short for one test.
func fastAliasWait(t *testing.T, settle, timeout time.Duration) {
	t.Helper()
	oldSettle, oldTimeout := aliasSettle, aliasWaitTimeout
	aliasSettle, aliasWaitTimeout = settle, timeout
	t.Cleanup(func() { aliasSettle, aliasWaitTimeout = oldSettle, oldTimeout })
}

func aliasChecks(tr *fakeTransport) int {
	n := 0
	for _, e := range tr.getCalls {
		if e == aliasListEndpoint {
			n++
		}
	}
	return n
}

// errGetTransport fails the alias list GET the way a key without the
// `Firewall: Rules` privilege does.
type errGetTransport struct{ *fakeTransport }

func (e errGetTransport) get(ctx context.Context, endpoint string) (json.RawMessage, error) {
	if endpoint == aliasListEndpoint {
		return nil, errors.New("403 Forbidden")
	}
	return e.fakeTransport.get(ctx, endpoint)
}

func TestWaitForAliasesWaitsTheSettleTimeThenReappliesOnce(t *testing.T) {
	fastAliasWait(t, 50*time.Millisecond, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone, aliasesPresent}}

	start := time.Now()
	require.NoError(t, waitForAliases(context.Background(), tr, []string{"__qfeeds_malware_ip"}, []string{reconfigure}))
	assert.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond, "the re-apply waits out the settle time")
	assert.Equal(t, 2, aliasChecks(tr))
	require.Len(t, tr.posts, 1, "exactly one extra apply")
	assert.Equal(t, reconfigure, tr.posts[0].endpoint)
}

func TestWaitForAliasesNeverPresentFailsNamingTheMissing(t *testing.T) {
	fastAliasWait(t, 10*time.Millisecond, 45*time.Millisecond)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesOther}}

	err := waitForAliases(context.Background(), tr, []string{"__qfeeds_malware_ip", "bogons"}, []string{reconfigure})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"__qfeeds_malware_ip"`)
	assert.NotContains(t, err.Error(), `"bogons"`, "only the missing names")
	assert.NotEmpty(t, tr.posts, "re-applied before giving up")
}

func TestWaitForAliasesWithoutApplyFailsAfterOneCheck(t *testing.T) {
	fastAliasWait(t, time.Hour, time.Hour)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}

	err := waitForAliases(context.Background(), tr, []string{"x"}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"x"`)
	assert.Equal(t, 1, aliasChecks(tr))
	assert.Empty(t, tr.posts)
}

func TestWaitForAliasesReapplyFailureIsAnApplyError(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}
	tr.postErr = map[string]error{reconfigure: errors.New("boom")}

	err := waitForAliases(context.Background(), tr, []string{"x"}, []string{reconfigure})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")
	var applyErr *applyError
	assert.ErrorAs(t, err, &applyErr)
	require.Len(t, tr.posts, 1)
}

func TestMissingAliasesReplyShapes(t *testing.T) {
	for body, wantErr := range map[string]bool{
		aliasesNone:                   false,
		aliasesOther:                  false,
		`{}`:                          true,
		`{"aliases":{"label":"x"}}`:   true,
		`{"aliases":{"items":"x"}}`:   true,
		`{"aliases":{"items":["a"]}}`: true,
		`<html>`:                      true,
	} {
		tr := newFake(mdnsLive)
		tr.gets = map[string][]string{aliasListEndpoint: {body}}
		missing, err := missingAliases(context.Background(), tr, []string{"bogons"})
		if wantErr {
			assert.ErrorContains(t, err, "unexpected reply", body)
			continue
		}
		require.NoError(t, err, body)
		assert.Equal(t, body == aliasesNone, len(missing) == 1, body)
	}
}

func TestAliasNamePattern(t *testing.T) {
	assert.True(t, aliasNamePattern.MatchString("__qfeeds_malware_ip"))
	assert.False(t, aliasNamePattern.MatchString("abcdefghijabcdefghijabcdefghij12"), "32 characters")
}

// withAliases sets wait_for_aliases on a plan.
func withAliases(t *testing.T, plan *tfsdk.Plan, aliases []string) {
	t.Helper()
	ctx := context.Background()
	var m settingsResourceModel
	require.False(t, plan.Get(ctx, &m).HasError())
	set, diags := types.SetValueFrom(ctx, types.StringType, aliases)
	require.False(t, diags.HasError())
	m.WaitForAliases = set
	require.False(t, plan.Set(ctx, m).HasError())
}

// createWithAliases runs Create for a plan that changes `enabled` and waits
// for the given aliases.
func createWithAliases(t *testing.T, tr transport, aliases []string) resource.CreateResponse {
	t.Helper()
	ctx := context.Background()
	r, req, _ := updateFixture(t, newFake(mdnsLive), "1", "0", true)
	r.tr = tr
	plan := req.Plan
	var m settingsResourceModel
	require.False(t, plan.Get(ctx, &m).HasError())
	m.Applied = types.BoolUnknown()
	m.Id = types.StringUnknown()
	require.False(t, plan.Set(ctx, m).HasError())
	withAliases(t, &plan, aliases)

	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Schema.Type().TerraformType(ctx), nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	return resp
}

// updateWithAliases runs Update from prior enabled = 1 to the planned value,
// waiting for the given aliases.
func updateWithAliases(t *testing.T, tr *fakeTransport, planEnabled string, aliases []string) resource.UpdateResponse {
	t.Helper()
	ctx := context.Background()
	r, req, prior := updateFixture(t, tr, "1", planEnabled, true)
	withAliases(t, &req.Plan, aliases)
	resp := resource.UpdateResponse{State: tfsdk.State{Schema: req.State.Schema, Raw: prior.Raw.Copy()}}
	r.Update(ctx, req, &resp)
	return resp
}

func TestCreateWaitsForAliasesAfterTheApply(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone, aliasesPresent}}

	resp := createWithAliases(t, tr, []string{"__qfeeds_malware_ip"})
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, []string{"mdnsrepeater/settings/set", reconfigure, reconfigure},
		[]string{tr.posts[0].endpoint, tr.posts[1].endpoint, tr.posts[2].endpoint}, "set, apply, one re-apply")
	require.Len(t, tr.posts, 3)

	var m settingsResourceModel
	require.False(t, resp.State.Get(context.Background(), &m).HasError())
	var names []string
	require.False(t, m.WaitForAliases.ElementsAs(context.Background(), &names, false).HasError())
	assert.Equal(t, []string{"__qfeeds_malware_ip"}, names, "kept as configured")
	assert.True(t, m.Applied.ValueBool())
}

func TestCreateMissingAliasIsAnErrorNotAWarning(t *testing.T) {
	fastAliasWait(t, 5*time.Millisecond, 20*time.Millisecond)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}

	resp := createWithAliases(t, tr, []string{"__qfeeds_malware_ip"})
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "__qfeeds_malware_ip")
	assert.Zero(t, resp.Diagnostics.WarningsCount())
	assert.True(t, resp.State.Raw.IsNull(), "not created, so the next apply checks again")
}

func TestCreateFailedReapplyInTheWaitIsAnErrorWithoutState(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}
	failing := &failSecondApply{fakeTransport: tr}

	resp := createWithAliases(t, failing, []string{"__qfeeds_malware_ip"})
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "boom")
	assert.Zero(t, resp.Diagnostics.WarningsCount())
	assert.True(t, resp.State.Raw.IsNull())
}

func TestCreateAliasListErrorSurfaces(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	resp := createWithAliases(t, errGetTransport{newFake(mdnsLive)}, []string{"__qfeeds_malware_ip"})
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, aliasListEndpoint)
	assert.Contains(t, detail, "403")
}

func TestCreateApplyFailureSkipsTheAliasCheck(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}
	tr.postErr = map[string]error{reconfigure: errors.New("boom")}

	resp := createWithAliases(t, tr, []string{"__qfeeds_malware_ip"})
	assert.False(t, resp.Diagnostics.HasError())
	require.Equal(t, 1, resp.Diagnostics.WarningsCount())
	assert.Contains(t, resp.Diagnostics.Warnings()[0].Detail(), "boom")
	assert.Zero(t, aliasChecks(tr))
	_, applied := appliedOf(t, resp.State)
	assert.False(t, applied)
}

func TestUpdateWithoutChangeStillChecksAliases(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive) // live enabled = 1, equal to the plan
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesPresent}}

	resp := updateWithAliases(t, tr, "1", []string{"__qfeeds_malware_ip"})
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Empty(t, tr.posts, "no write, no re-apply")
	assert.Equal(t, 1, aliasChecks(tr))
}

func TestUpdateFailedWaitSavesValuesWithAppliedFalse(t *testing.T) {
	fastAliasWait(t, 5*time.Millisecond, 20*time.Millisecond)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}

	resp := updateWithAliases(t, tr, "0", []string{"__qfeeds_malware_ip"})
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "__qfeeds_malware_ip")
	enabled, applied := appliedOf(t, resp.State)
	assert.Equal(t, "0", enabled, "the saved values are kept")
	assert.False(t, applied, "so the next apply re-applies and waits again")
}

func TestUpdateApplyFailureSkipsTheAliasCheck(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}
	tr.postErr = map[string]error{reconfigure: errors.New("boom")}

	resp := updateWithAliases(t, tr, "0", []string{"__qfeeds_malware_ip"})
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "boom")
	assert.Zero(t, aliasChecks(tr))
	_, applied := appliedOf(t, resp.State)
	assert.False(t, applied)
}

// failSecondApply lets the first apply through and fails the re-apply.
type failSecondApply struct {
	*fakeTransport
	applies int
}

func (f *failSecondApply) post(ctx context.Context, endpoint string, body map[string]any) (json.RawMessage, error) {
	if endpoint == reconfigure {
		f.applies++
		if f.applies > 1 {
			return nil, errors.New("boom")
		}
	}
	return f.fakeTransport.post(ctx, endpoint, body)
}
