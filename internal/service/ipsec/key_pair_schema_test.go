package ipsec

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"sync"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/ipsec"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testKeyPairID = "0a1b2c3d-0000-4000-8000-000000000007"

// Placeholder PEM bodies; the provider does not parse keys, core validates them.
const (
	testPub  = "-----BEGIN PUBLIC KEY-----\nQUJDREVGRw==\nSElKS0xNTg==\n-----END PUBLIC KEY-----"
	testPriv = "-----BEGIN PRIVATE KEY-----\nVVZXWFla\nYWJjZGVm\n-----END PRIVATE KEY-----"
)

func baseKeyPairModel() keyPairResourceModel {
	return keyPairResourceModel{
		Name:        types.StringValue("site-b"),
		KeyType:     types.StringValue("rsa"),
		PublicKey:   newPEMValue(testPub),
		PrivateKey:  newPEMValue(testPriv),
		KeySize:     types.Int64Value(2048),
		Fingerprint: types.StringValue("aa:bb:cc"),
		Id:          types.StringValue(testKeyPairID),
	}
}

func TestKeyPairSchema(t *testing.T) {
	s := keyPairResourceSchema()
	diags := s.ValidateImplementation(context.Background())
	require.False(t, diags.HasError(), "schema implementation: %v", diags)

	var fields, attrs []string
	rt := reflect.TypeOf(keyPairResourceModel{})
	for i := 0; i < rt.NumField(); i++ {
		fields = append(fields, rt.Field(i).Tag.Get("tfsdk"))
	}
	for name := range s.Attributes {
		attrs = append(attrs, name)
	}
	sort.Strings(fields)
	sort.Strings(attrs)
	assert.Equal(t, fields, attrs)

	assert.True(t, s.Attributes["private_key"].IsSensitive(), "the private key is sensitive in plan and state")
	assert.False(t, s.Attributes["public_key"].IsSensitive())
	assert.True(t, s.Attributes["private_key"].IsOptional(), "a public-key-only pair has no private key")
	assert.True(t, s.Attributes["key_size"].IsComputed())
	assert.True(t, s.Attributes["fingerprint"].IsComputed())
}

func TestNormalizePEM(t *testing.T) {
	want := testPub
	for name, in := range map[string]string{
		"lf":             testPub,
		"trailing lf":    testPub + "\n",
		"crlf":           "-----BEGIN PUBLIC KEY-----\r\nQUJDREVGRw==\r\nSElKS0xNTg==\r\n-----END PUBLIC KEY-----\r\n",
		"cr":             "-----BEGIN PUBLIC KEY-----\rQUJDREVGRw==\rSElKS0xNTg==\r-----END PUBLIC KEY-----",
		"padded":         "\n\n  -----BEGIN PUBLIC KEY-----  \n QUJDREVGRw== \nSElKS0xNTg==\t\n-----END PUBLIC KEY-----\n\n\n",
		"heredoc indent": "  -----BEGIN PUBLIC KEY-----\n  QUJDREVGRw==\n  SElKS0xNTg==\n  -----END PUBLIC KEY-----\n",
	} {
		assert.Equal(t, want, normalizePEM(in), name)
	}
	assert.Equal(t, "", normalizePEM(" \r\n "))
	assert.NotEqual(t, want, normalizePEM("-----BEGIN PUBLIC KEY-----\nOTHER\n-----END PUBLIC KEY-----"))
}

func TestPEMSemanticEquals(t *testing.T) {
	ctx := context.Background()
	stored := newPEMValue(testPub)
	eq, diags := stored.StringSemanticEquals(ctx, newPEMValue(testPub+"\r\n"))
	require.False(t, diags.HasError())
	assert.True(t, eq, "whitespace-only difference is equal")
	eq, _ = stored.StringSemanticEquals(ctx, newPEMValue("-----BEGIN PUBLIC KEY-----\nOTHER\n-----END PUBLIC KEY-----"))
	assert.False(t, eq, "a different key is a diff")
}

func TestKeyPairWireFormat(t *testing.T) {
	m := baseKeyPairModel()
	m.PublicKey = newPEMValue(testPub + "\r\n")
	m.PrivateKey = newPEMValue("\r\n" + testPriv + "\r\n")
	sent, err := convertKeyPairSchemaToStruct(&m)
	require.NoError(t, err)
	raw, err := json.Marshal(sent)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, "site-b", payload["name"])
	assert.Equal(t, "rsa", payload["keyType"])
	assert.Equal(t, testPub+"\r\n", payload["publicKey"], "keys are sent verbatim")
	assert.Equal(t, "\r\n"+testPriv+"\r\n", payload["privateKey"])
	assert.Equal(t, "", payload["keySize"], "computed fields are not sent from the plan")
	assert.Equal(t, "", payload["keyFingerprint"])
}

func TestKeyPairRoundTrip(t *testing.T) {
	m := baseKeyPairModel()
	sent, err := convertKeyPairSchemaToStruct(&m)
	require.NoError(t, err)
	sent.KeySize, sent.KeyFingerprint = "2048", "aa:bb:cc"
	back, err := convertKeyPairStructToSchema(sent)
	require.NoError(t, err)
	back.Id = m.Id
	assert.Equal(t, m, *back)

	empty, err := convertKeyPairStructToSchema(&ipsec.IPsecKeyPair{})
	require.NoError(t, err)
	assert.True(t, empty.KeySize.IsNull(), "no size reads as null")
}

// liveKeyPair is the shape core returns: an option map for the key type, the
// computed size as a string, and the private key in the clear.
const liveKeyPair = `{"keyPair":{"name":"site-b",
	"keyType":{"rsa":{"value":"RSA","selected":1},"ecdsa":{"value":"ECDSA","selected":0}},
	"publicKey":"-----BEGIN PUBLIC KEY-----\r\nQUJDREVGRw==\r\nSElKS0xNTg==\r\n-----END PUBLIC KEY-----\r\n",
	"privateKey":"-----BEGIN PRIVATE KEY-----\nVVZXWFla\nYWJjZGVm\n-----END PRIVATE KEY-----",
	"keySize":"2048","keyFingerprint":"aa:bb:cc"}}`

func TestKeyPairReadReturnsPrivateKey(t *testing.T) {
	r, _ := newFakeKeyPairResource(t, liveKeyPair)
	got, err := r.readBack(context.Background(), testKeyPairID)
	require.NoError(t, err)
	assert.Equal(t, "rsa", got.KeyType.ValueString())
	assert.Equal(t, int64(2048), got.KeySize.ValueInt64())
	assert.Equal(t, "aa:bb:cc", got.Fingerprint.ValueString())
	assert.Equal(t, testPriv, got.PrivateKey.ValueString(), "the private key is read back, so drift shows")
	eq, _ := got.PublicKey.StringSemanticEquals(context.Background(), newPEMValue(testPub))
	assert.True(t, eq, "a CRLF-stored key equals the normalised one")
}

func TestKeyPairImportRejectsNames(t *testing.T) {
	r := &keyPairResource{}
	s := keyPairResourceSchema()
	for id, wantErr := range map[string]bool{"site-b": true, "": true, testKeyPairID: false} {
		m := baseKeyPairModel()
		raw := tfsdk.State{Schema: s}
		require.False(t, raw.Set(context.Background(), &m).HasError())
		resp := &resource.ImportStateResponse{State: raw}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "id %q: %v", id, resp.Diagnostics)
		if !wantErr {
			var got types.String
			require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
			assert.Equal(t, id, got.ValueString())
		}
	}
}

type fakeKeyPairCore struct {
	mu     sync.Mutex
	writes []map[string]any
	paths  []string
}

func newFakeKeyPairResource(t *testing.T, getBody string) (*keyPairResource, *fakeKeyPairCore) {
	t.Helper()
	core := &fakeKeyPairCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		core.mu.Lock()
		core.paths = append(core.paths, r.Method+" "+r.URL.Path)
		core.mu.Unlock()
		switch r.URL.Path {
		case "/api/ipsec/key_pairs/get_item/" + testKeyPairID:
			_, _ = io.WriteString(w, getBody)
		case "/api/ipsec/key_pairs/add_item", "/api/ipsec/key_pairs/set_item/" + testKeyPairID:
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			core.mu.Lock()
			core.writes = append(core.writes, wrapped["keyPair"])
			core.mu.Unlock()
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testKeyPairID+`"}`)
		case "/api/ipsec/key_pairs/del_item/" + testKeyPairID:
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return &keyPairResource{client: opnsense.NewClient(client)}, core
}

func TestKeyPairCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	r, core := newFakeKeyPairResource(t, liveKeyPair)
	s := keyPairResourceSchema()

	m := baseKeyPairModel()
	m.Id, m.KeySize, m.Fingerprint = types.StringUnknown(), types.Int64Unknown(), types.StringUnknown()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, cresp)
	require.False(t, cresp.Diagnostics.HasError(), "%v", cresp.Diagnostics)
	assert.Equal(t, testPub, core.writes[0]["publicKey"])
	assert.Equal(t, "rsa", core.writes[0]["keyType"])
	var got keyPairResourceModel
	require.False(t, cresp.State.Get(ctx, &got).HasError())
	assert.Equal(t, testKeyPairID, got.Id.ValueString())
	assert.Equal(t, int64(2048), got.KeySize.ValueInt64(), "state takes the computed size from the read-back")
	assert.Contains(t, core.paths, "POST /api/ipsec/key_pairs/add_item")
	assert.Contains(t, core.paths, "GET /api/ipsec/key_pairs/get_item/"+testKeyPairID)
	assert.Contains(t, core.paths, "POST /api/ipsec/service/reconfigure", "a write reconfigures ipsec")

	m = baseKeyPairModel()
	m.Name = types.StringValue("site-b-renamed")
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(ctx, &m).HasError())
	old := baseKeyPairModel()
	require.False(t, state.Set(ctx, &old).HasError())
	uresp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, uresp)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "site-b-renamed", core.writes[1]["name"])
	assert.Contains(t, core.paths, "POST /api/ipsec/key_pairs/set_item/"+testKeyPairID)

	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	assert.False(t, dresp.Diagnostics.HasError(), "%v", dresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/ipsec/key_pairs/del_item/"+testKeyPairID)
}

func TestKeyPairReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	r, _ := newFakeKeyPairResource(t, `[]`)
	s := keyPairResourceSchema()
	state := tfsdk.State{Schema: s}
	m := baseKeyPairModel()
	require.False(t, state.Set(ctx, &m).HasError())

	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull(), "the resource is removed from state")

	_, err := r.readBack(ctx, testKeyPairID)
	var nf *errs.NotFoundError
	require.ErrorAs(t, err, &nf)
}

func TestKeyPairDerivedFieldsPlan(t *testing.T) {
	ctx := context.Background()
	s := keyPairResourceSchema()
	run := func(mutate func(*keyPairResourceModel)) (types.Int64, types.String) {
		prior := baseKeyPairModel()
		state := tfsdk.State{Schema: s}
		require.False(t, state.Set(ctx, &prior).HasError())
		next := baseKeyPairModel()
		mutate(&next)
		next.KeySize, next.Fingerprint = types.Int64Unknown(), types.StringUnknown()
		plan := tfsdk.Plan{Schema: s}
		require.False(t, plan.Set(ctx, &next).HasError())

		ireq := planmodifier.Int64Request{Plan: plan, State: state, PlanValue: types.Int64Unknown(), StateValue: prior.KeySize}
		iresp := &planmodifier.Int64Response{PlanValue: types.Int64Unknown()}
		keyDerivedInt64{}.PlanModifyInt64(ctx, ireq, iresp)
		sreq := planmodifier.StringRequest{Plan: plan, State: state, PlanValue: types.StringUnknown(), StateValue: prior.Fingerprint}
		sresp := &planmodifier.StringResponse{PlanValue: types.StringUnknown()}
		keyDerivedString{}.PlanModifyString(ctx, sreq, sresp)
		return iresp.PlanValue, sresp.PlanValue
	}

	size, fp := run(func(m *keyPairResourceModel) {
		m.Name = types.StringValue("renamed")
		m.PublicKey = newPEMValue(testPub + "\r\n")
	})
	assert.Equal(t, int64(2048), size.ValueInt64(), "name or whitespace changes keep the computed size")
	assert.Equal(t, "aa:bb:cc", fp.ValueString())

	for name, mutate := range map[string]func(*keyPairResourceModel){
		"key type": func(m *keyPairResourceModel) { m.KeyType = types.StringValue("ecdsa") },
		"public key": func(m *keyPairResourceModel) {
			m.PublicKey = newPEMValue("-----BEGIN PUBLIC KEY-----\nOTHER\n-----END PUBLIC KEY-----")
		},
		"private key": func(m *keyPairResourceModel) {
			m.PrivateKey = newPEMValue("-----BEGIN PRIVATE KEY-----\nOTHER\n-----END PRIVATE KEY-----")
		},
	} {
		size, fp := run(mutate)
		assert.True(t, size.IsUnknown(), name)
		assert.True(t, fp.IsUnknown(), name)
	}
}

func TestPEMSemanticPlan(t *testing.T) {
	ctx := context.Background()
	run := func(config, state types.String) types.String {
		resp := &planmodifier.StringResponse{PlanValue: config}
		pemSemanticPlan{}.PlanModifyString(ctx, planmodifier.StringRequest{ConfigValue: config, PlanValue: config, StateValue: state}, resp)
		return resp.PlanValue
	}
	stored := types.StringValue(testPub)
	assert.Equal(t, stored, run(types.StringValue(" "+testPub+"\r\n"), stored), "whitespace-only difference keeps the stored text")
	other := types.StringValue("-----BEGIN PUBLIC KEY-----\nOTHER\n-----END PUBLIC KEY-----")
	assert.Equal(t, other, run(other, stored), "a different key plans the change")
	assert.Equal(t, other, run(other, types.StringNull()), "no prior state plans the configured value")
}

func TestPEMValueRedactsString(t *testing.T) {
	assert.NotContains(t, newPEMValue(testPriv).String(), "PRIVATE")
	assert.NotContains(t, newPEMValue(testPriv).String(), "VVZX")
	assert.Equal(t, "<null>", pemValue{StringValue: types.StringNull()}.String())
}

func TestKeyPairValidateConfigRequiresKeys(t *testing.T) {
	ctx := context.Background()
	s := keyPairResourceSchema()
	r := &keyPairResource{}
	null, unknown := types.StringNull(), types.StringUnknown()
	check := func(pub, priv types.String) bool {
		m := baseKeyPairModel()
		m.PublicKey, m.PrivateKey = pemValue{StringValue: pub}, pemValue{StringValue: priv}
		state := tfsdk.State{Schema: s}
		require.False(t, state.Set(ctx, &m).HasError())
		resp := &resource.ValidateConfigResponse{}
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: state.Raw}}, resp)
		return resp.Diagnostics.HasError()
	}
	pub, priv := types.StringValue(testPub), types.StringValue(testPriv)
	assert.False(t, check(pub, priv))
	assert.False(t, check(pub, types.StringValue("")), "empty private key: public-key-only pair")
	assert.True(t, check(pub, null), "an omitted private key would clear the live one")
	assert.True(t, check(null, priv))
	assert.True(t, check(types.StringValue(" \n"), priv), "empty public key")
	assert.True(t, check(types.StringValue(""), priv))
	assert.False(t, check(unknown, unknown))
}
