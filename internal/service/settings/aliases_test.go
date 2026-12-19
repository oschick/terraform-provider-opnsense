package settings

import (
	"context"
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

func TestWaitForAliasesPresentAtOnce(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesPresent}}

	require.NoError(t, waitForAliases(context.Background(), tr, []string{"__qfeeds_malware_ip", "bogons"}, []string{reconfigure}, time.Now()))
	assert.Equal(t, 1, aliasChecks(tr))
	assert.Empty(t, tr.posts, "no re-apply")
}

func TestWaitForAliasesReappliesOnceThenFindsThem(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesOther, aliasesPresent}}

	require.NoError(t, waitForAliases(context.Background(), tr, []string{"__qfeeds_malware_ip"}, []string{reconfigure}, time.Now()))
	assert.Equal(t, 2, aliasChecks(tr))
	require.Len(t, tr.posts, 1, "exactly one extra apply")
	assert.Equal(t, reconfigure, tr.posts[0].endpoint)
}

func TestWaitForAliasesWaitsForTheSettleTime(t *testing.T) {
	fastAliasWait(t, 50*time.Millisecond, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone, aliasesPresent}}

	start := time.Now()
	require.NoError(t, waitForAliases(context.Background(), tr, []string{"__qfeeds_malware_ip"}, []string{reconfigure}, start))
	assert.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond, "the re-apply waits out the settle time after the apply")
	require.Len(t, tr.posts, 1)
}

func TestWaitForAliasesNeverPresentFailsNamingTheMissing(t *testing.T) {
	fastAliasWait(t, 10*time.Millisecond, 45*time.Millisecond)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesOther}}

	err := waitForAliases(context.Background(), tr, []string{"__qfeeds_malware_ip", "bogons"}, []string{reconfigure}, time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "__qfeeds_malware_ip")
	assert.NotContains(t, err.Error(), `"bogons"`, "only the missing names")
	assert.Contains(t, err.Error(), "licen")
	assert.NotEmpty(t, tr.posts, "re-applied before giving up")
	for _, p := range tr.posts {
		assert.Equal(t, reconfigure, p.endpoint)
	}
}

func TestWaitForAliasesReapplyFailureErrors(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone}}
	tr.postErr = map[string]error{reconfigure: errors.New("boom")}

	err := waitForAliases(context.Background(), tr, []string{"x"}, []string{reconfigure}, time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")
	require.Len(t, tr.posts, 1)
}

func TestAliasNamePattern(t *testing.T) {
	for in, want := range map[string]bool{
		"__qfeeds_malware_ip":              true,
		"bogons":                           true,
		"A_1":                              true,
		"":                                 false,
		"a-b":                              false,
		"a b":                              false,
		"a,b":                              false,
		"abcdefghijabcdefghijabcdefghij12": false, // 32 characters
		"abcdefghijabcdefghijabcdefghij1":  true,
	} {
		assert.Equal(t, want, aliasNamePattern.MatchString(in), in)
	}
}

// createWithAliases runs Create for a plan that changes `enabled` and waits
// for the given aliases.
func createWithAliases(t *testing.T, tr *fakeTransport, aliases []string) resource.CreateResponse {
	t.Helper()
	ctx := context.Background()
	r, req, _ := updateFixture(t, tr, "1", "0", true)
	plan := req.Plan
	var m settingsResourceModel
	require.False(t, plan.Get(ctx, &m).HasError())
	m.Applied = types.BoolUnknown()
	m.Id = types.StringUnknown()
	set, diags := types.SetValueFrom(ctx, types.StringType, aliases)
	require.False(t, diags.HasError())
	m.WaitForAliases = set
	require.False(t, plan.Set(ctx, m).HasError())

	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Schema.Type().TerraformType(ctx), nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	return resp
}

func TestCreateWaitsForAliasesAfterTheApply(t *testing.T) {
	fastAliasWait(t, 0, time.Second)
	tr := newFake(mdnsLive)
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesNone, aliasesPresent}}

	resp := createWithAliases(t, tr, []string{"__qfeeds_malware_ip"})
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	require.Len(t, tr.posts, 3, "set, apply, one re-apply")
	assert.Equal(t, []string{"mdnsrepeater/settings/set", reconfigure, reconfigure},
		[]string{tr.posts[0].endpoint, tr.posts[1].endpoint, tr.posts[2].endpoint})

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
	ctx := context.Background()
	tr := newFake(mdnsLive) // live enabled = 1, equal to the plan
	tr.gets = map[string][]string{aliasListEndpoint: {aliasesPresent}}
	r, req, prior := updateFixture(t, tr, "1", "1", true)
	var m settingsResourceModel
	require.False(t, req.Plan.Get(ctx, &m).HasError())
	m.WaitForAliases, _ = types.SetValueFrom(ctx, types.StringType, []string{"__qfeeds_malware_ip"})
	require.False(t, req.Plan.Set(ctx, m).HasError())

	resp := resource.UpdateResponse{State: tfsdk.State{Schema: req.State.Schema, Raw: prior.Raw.Copy()}}
	r.Update(ctx, req, &resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Empty(t, tr.posts)
	assert.Equal(t, 1, aliasChecks(tr))
}
