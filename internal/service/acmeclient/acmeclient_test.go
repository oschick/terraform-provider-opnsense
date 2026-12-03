package acmeclient

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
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
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testID      = "0a1b2c3d-0000-4000-8000-0000000000a1"
	testAccount = "0a1b2c3d-0000-4000-8000-0000000000b1"
	testVal     = "0a1b2c3d-0000-4000-8000-0000000000b2"
	testAct1    = "0a1b2c3d-0000-4000-8000-0000000000b3"
	testAct2    = "0a1b2c3d-0000-4000-8000-0000000000b4"
)

func strSet(v ...string) types.Set {
	if len(v) == 0 {
		return tools.StringSliceToSet(nil) // the provider's own empty set, which has nil elements
	}
	vals := make([]attr.Value, len(v))
	for i, s := range v {
		vals[i] = types.StringValue(s)
	}
	set, _ := types.SetValue(types.StringType, vals)
	return set
}

func accountModel() accountResourceModel {
	return accountResourceModel{
		Enabled: types.BoolValue(true), Name: types.StringValue("openbao"), Description: types.StringValue("OpenBao CA"),
		Email: types.StringValue("pki@example.test"), CA: types.StringValue("custom"),
		CustomCA: types.StringValue("https://ca.example.test/acme/directory"),
		EabKid:   types.StringValue("kid-1"), EabHmac: types.StringValue("hmac-secret-value"), Id: types.StringValue(testID),
	}
}

func validationModel() validationResourceModel {
	return validationResourceModel{
		Enabled: types.BoolValue(true), Name: types.StringValue("http"), Description: types.StringValue("HTTP-01"),
		Method: types.StringValue("http01"), HTTPService: types.StringValue("opnsense"),
		HTTPOpnAutodiscovery: types.BoolValue(false), HTTPOpnInterface: types.StringValue("lan"),
		HTTPOpnIPAddresses: strSet("10.0.0.1", "10.0.0.2"), Id: types.StringValue(testID),
	}
}

func actionModel() actionResourceModel {
	return actionResourceModel{
		Enabled: types.BoolValue(true), Name: types.StringValue("gui"), Description: types.StringValue("Restart GUI"),
		Type: types.StringValue("configd_restart_gui"), Id: types.StringValue(testID),
	}
}

func certificateModel() certificateResourceModel {
	return certificateResourceModel{
		Enabled: types.BoolValue(false), Name: types.StringValue("fw.example.test"), Description: types.StringValue("firewall"),
		AltNames: strSet("a.example.test", "b.example.test"), Account: types.StringValue(testAccount),
		ValidationMethod: types.StringValue(testVal), RestartActions: strSet(testAct1, testAct2),
		KeyLength: types.StringValue("key_ec256"), AutoRenewal: types.BoolValue(true),
		RenewInterval: types.Int64Value(60), Id: types.StringValue(testID),
	}
}

// Models with every optional unset.
func minimalAccount() accountResourceModel {
	m := accountModel()
	m.Description, m.Email, m.CustomCA, m.EabKid, m.EabHmac = types.StringValue(""), types.StringValue(""), types.StringValue(""), types.StringValue(""), types.StringValue("")
	m.CA = types.StringValue("letsencrypt_test")
	return m
}

func TestSchemasImplementAndMatchModels(t *testing.T) {
	for name, tt := range map[string]struct {
		s     schema.Schema
		model any
	}{
		"account":     {accountResourceSchema(), accountResourceModel{}},
		"validation":  {validationResourceSchema(), validationResourceModel{}},
		"action":      {actionResourceSchema(), actionResourceModel{}},
		"certificate": {certificateResourceSchema(), certificateResourceModel{}},
	} {
		t.Run(name, func(t *testing.T) {
			diags := tt.s.ValidateImplementation(context.Background())
			require.False(t, diags.HasError(), "%v", diags)
			var fields, attrs []string
			rt := reflect.TypeOf(tt.model)
			for i := 0; i < rt.NumField(); i++ {
				fields = append(fields, rt.Field(i).Tag.Get("tfsdk"))
			}
			for n := range tt.s.Attributes {
				attrs = append(attrs, n)
			}
			sort.Strings(fields)
			sort.Strings(attrs)
			assert.Equal(t, fields, attrs)
		})
	}
}

func TestSchemaNeverMapsHiddenOrSecretCoreFields(t *testing.T) {
	for _, s := range []schema.Schema{accountResourceSchema(), certificateResourceSchema()} {
		for _, banned := range []string{"key", "status_code", "statuscode", "status_last_update", "cert_ref_id", "last_update"} {
			assert.NotContains(t, s.Attributes, banned)
		}
	}
}

func TestSchemaRequiredOptionalAndModifiers(t *testing.T) {
	// Core-required and behaviour-critical fields are Required.
	required := map[string][]string{
		"account":     {"enabled", "name", "ca"},
		"validation":  {"enabled", "name", "method", "http_service", "http_opn_autodiscovery"},
		"action":      {"enabled", "name", "type"},
		"certificate": {"enabled", "name", "account", "validation_method", "key_length", "auto_renewal", "renew_interval"},
	}
	schemas := map[string]schema.Schema{
		"account": accountResourceSchema(), "validation": validationResourceSchema(),
		"action": actionResourceSchema(), "certificate": certificateResourceSchema(),
	}
	for kind, s := range schemas {
		for n, a := range s.Attributes {
			switch {
			case n == "id":
				assert.True(t, a.IsComputed() && !a.IsOptional() && !a.IsRequired())
			case contains(required[kind], n):
				assert.True(t, a.IsRequired(), "%s.%s", kind, n)
			default:
				assert.True(t, a.IsOptional() && a.IsComputed(), "%s.%s is Optional+Computed", kind, n)
			}
			// No static defaults and no RequiresReplace: at most UseStateForUnknown.
			switch v := a.(type) {
			case schema.StringAttribute:
				assert.Nil(t, v.Default)
				assert.LessOrEqual(t, len(v.PlanModifiers), 1, "%s.%s", kind, n)
				for _, m := range v.PlanModifiers {
					assert.NotContains(t, m.Description(context.Background()), "replace", "%s.%s", kind, n)
				}
			case schema.SetAttribute:
				assert.Nil(t, v.Default)
				assert.Len(t, v.PlanModifiers, 1)
			}
		}
	}
	hmac := accountResourceSchema().Attributes["eab_hmac"].(schema.StringAttribute)
	assert.True(t, hmac.Sensitive && hmac.Optional)
	assert.False(t, accountResourceSchema().Attributes["eab_kid"].(schema.StringAttribute).Sensitive)
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func TestModelRoundTrips(t *testing.T) {
	t.Run("account", func(t *testing.T) {
		for name, m := range map[string]accountResourceModel{"all fields": accountModel(), "optionals empty": minimalAccount()} {
			assert.Equal(t, &m, convertAccountStructToSchema(convertAccountSchemaToStruct(&m), testID), name)
		}
	})
	t.Run("validation", func(t *testing.T) {
		min := validationModel()
		min.Description, min.HTTPOpnInterface, min.HTTPOpnIPAddresses = types.StringValue(""), types.StringValue(""), strSet()
		min.HTTPOpnAutodiscovery = types.BoolValue(true)
		for name, m := range map[string]validationResourceModel{"all fields": validationModel(), "optionals empty": min} {
			assert.Equal(t, &m, convertValidationStructToSchema(convertValidationSchemaToStruct(&m), testID), name)
		}
	})
	t.Run("action", func(t *testing.T) {
		m := actionModel()
		assert.Equal(t, &m, convertActionStructToSchema(convertActionSchemaToStruct(&m), testID))
	})
	t.Run("certificate", func(t *testing.T) {
		min := certificateModel()
		min.Description, min.AltNames, min.RestartActions = types.StringValue(""), strSet(), strSet()
		for name, m := range map[string]certificateResourceModel{"all fields": certificateModel(), "optionals empty": min} {
			assert.Equal(t, &m, convertCertificateStructToSchema(convertCertificateSchemaToStruct(&m), testID), name)
		}
	})
}

// selected* are the response fields that OPNsense renders as selection maps.
var (
	selectedOne  = map[string]bool{"ca": true, "method": true, "http_service": true, "http_opn_interface": true, "type": true, "account": true, "validationMethod": true, "keyLength": true}
	selectedMany = map[string]bool{"http_opn_ipaddresses": true, "altNames": true, "restartActions": true}
	plurals      = map[string]string{"accounts": "account", "validations": "validation", "actions": "action", "certificates": "certificate"}
)

// fakeCore stands in for OPNsense: it stores the posted object per kind and
// serves it back in the selection-map form, or ignores writes when noop is set.
type fakeCore struct {
	mu     sync.Mutex
	stored map[string]map[string]any
	noop   bool
	posts  []map[string]any
	paths  []string
}

func (f *fakeCore) render(obj map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range obj {
		s, _ := v.(string)
		switch {
		case selectedOne[k]:
			out[k] = map[string]any{s: map[string]any{"value": s, "selected": 1}, "other": map[string]any{"value": "o", "selected": 0}}
		case selectedMany[k]:
			m := map[string]any{}
			for _, item := range strings.Split(s, ",") {
				if item != "" {
					m[item] = map[string]any{"value": item, "selected": 1}
				}
			}
			out[k] = m
		default:
			out[k] = v
		}
	}
	return out
}

func newFake(t *testing.T, seed map[string]map[string]any) (*fakeCore, opnsense.Client) {
	t.Helper()
	f := &fakeCore{stored: map[string]map[string]any{}}
	for k, v := range seed {
		f.stored[k] = v
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/acmeclient/"), "/")
		monad := plurals[parts[0]]
		switch {
		case parts[0] == "service":
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case parts[1] == "add" || parts[1] == "update":
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			f.posts = append(f.posts, wrapped[monad])
			if !f.noop {
				f.stored[monad] = wrapped[monad]
			}
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testID+`"}`)
		case parts[1] == "get":
			obj, ok := f.stored[monad]
			if !ok {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{monad: f.render(obj)})
		case parts[1] == "del":
			delete(f.stored, monad)
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return f, opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)}))
}

func (f *fakeCore) lastPost(t *testing.T) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.posts)
	return f.posts[len(f.posts)-1]
}

func keysOf(m map[string]any) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	sort.Strings(k)
	return k
}

func emptyRaw(t *testing.T, s schema.Schema) tftypes.Value {
	t.Helper()
	return tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)
}

type creator interface {
	Create(context.Context, resource.CreateRequest, *resource.CreateResponse)
	Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse)
	Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse)
}

func runCreate(t *testing.T, r creator, s schema.Schema, model any) *resource.CreateResponse {
	t.Helper()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(context.Background(), model).HasError())
	require.False(t, plan.SetAttribute(context.Background(), path.Root("id"), types.StringUnknown()).HasError())
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	return resp
}

func runUpdate(t *testing.T, r creator, s schema.Schema, prior, planned any) *resource.UpdateResponse {
	t.Helper()
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(context.Background(), planned).HasError())
	require.False(t, state.Set(context.Background(), prior).HasError())
	resp := &resource.UpdateResponse{State: state}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: state}, resp)
	return resp
}

func TestAccountCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	core, client := newFake(t, nil)
	r := newAccountResource().(*accountResource)
	r.client = client
	s := accountResourceSchema()

	m := accountModel()
	resp := runCreate(t, r, s, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got accountResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, m, got)
	assert.Equal(t, "custom", core.lastPost(t)["ca"])

	planned := m
	planned.Email = types.StringValue("new@example.test")
	uresp := runUpdate(t, r, s, &m, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "new@example.test", core.lastPost(t)["email"])
	assert.Contains(t, core.paths, "POST /api/acmeclient/accounts/update/"+testID)

	state := tfsdk.State{Schema: s}
	require.False(t, state.Set(ctx, &m).HasError())
	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	require.False(t, dresp.Diagnostics.HasError())
	assert.Contains(t, core.paths, "POST /api/acmeclient/accounts/del/"+testID)
}

func TestCreateReadsBackAllKinds(t *testing.T) {
	ctx := context.Background()
	t.Run("validation", func(t *testing.T) {
		_, client := newFake(t, nil)
		r := newValidationResource().(*validationResource)
		r.client = client
		m := validationModel()
		resp := runCreate(t, r, validationResourceSchema(), &m)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		var got validationResourceModel
		require.False(t, resp.State.Get(ctx, &got).HasError())
		assert.Equal(t, m, got)
	})
	t.Run("action", func(t *testing.T) {
		_, client := newFake(t, nil)
		r := newActionResource().(*actionResource)
		r.client = client
		m := actionModel()
		resp := runCreate(t, r, actionResourceSchema(), &m)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		var got actionResourceModel
		require.False(t, resp.State.Get(ctx, &got).HasError())
		assert.Equal(t, m, got)
	})
	t.Run("certificate", func(t *testing.T) {
		core, client := newFake(t, nil)
		r := newCertificateResource().(*certificateResource)
		r.client = client
		m := certificateModel()
		resp := runCreate(t, r, certificateResourceSchema(), &m)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		var got certificateResourceModel
		require.False(t, resp.State.Get(ctx, &got).HasError())
		assert.Equal(t, m, got)
		// A disabled certificate is stored as such and nothing but writes and the reconfigure is called.
		assert.Equal(t, "0", core.lastPost(t)["enabled"])
		for _, p := range core.paths {
			for _, banned := range []string{"sign", "revoke", "register", "automation", "removekey", "import"} {
				assert.NotContains(t, strings.ToLower(p), banned)
			}
		}
	})
}

func TestUnsetOptionalsAreUnknownInPlanAndTakeLiveValue(t *testing.T) {
	ctx := context.Background()
	_, client := newFake(t, nil)
	r := newCertificateResource().(*certificateResource)
	r.client = client
	s := certificateResourceSchema()

	m := certificateModel()
	m.Description, m.AltNames, m.RestartActions = types.StringUnknown(), types.SetUnknown(types.StringType), types.SetUnknown(types.StringType)
	resp := runCreate(t, r, s, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got certificateResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, "", got.Description.ValueString())
	assert.Empty(t, got.AltNames.Elements())
	assert.Empty(t, got.RestartActions.Elements())
}

func TestValidationPostsOnlyMappedKeys(t *testing.T) {
	core, client := newFake(t, nil)
	r := newValidationResource().(*validationResource)
	r.client = client
	m := validationModel()
	require.False(t, runCreate(t, r, validationResourceSchema(), &m).Diagnostics.HasError())
	posted := core.lastPost(t)
	assert.Equal(t, []string{"description", "enabled", "http_opn_autodiscovery", "http_opn_interface", "http_opn_ipaddresses", "http_service", "method", "name"}, keysOf(posted))
	for k := range posted {
		assert.False(t, strings.HasPrefix(k, "dns_") || strings.HasPrefix(k, "tlsalpn_") || strings.HasPrefix(k, "http_haproxy"), "unmapped key %s posted", k)
	}
	assert.Equal(t, "10.0.0.1,10.0.0.2", posted["http_opn_ipaddresses"])
}

func TestHiddenKeysAreNeverPosted(t *testing.T) {
	hidden := []string{"key", "statusCode", "statusLastUpdate", "certRefId", "lastUpdate"}
	for name, post := range map[string]func() map[string]any{
		"account": func() map[string]any {
			core, client := newFake(t, nil)
			r := newAccountResource().(*accountResource)
			r.client = client
			m := accountModel()
			require.False(t, runCreate(t, r, accountResourceSchema(), &m).Diagnostics.HasError())
			return core.lastPost(t)
		},
		"certificate": func() map[string]any {
			core, client := newFake(t, nil)
			r := newCertificateResource().(*certificateResource)
			r.client = client
			m := certificateModel()
			require.False(t, runCreate(t, r, certificateResourceSchema(), &m).Diagnostics.HasError())
			return core.lastPost(t)
		},
	} {
		posted := post()
		for _, h := range hidden {
			assert.NotContains(t, posted, h, name)
		}
	}
}

func TestCreateReadBackMismatchErrorsAndKeepsID(t *testing.T) {
	ctx := context.Background()
	// OPNsense says "saved" but stores something else.
	seed := map[string]map[string]any{"account": {
		"enabled": "1", "name": "stale", "description": "", "email": "", "ca": "custom",
		"custom_ca": "", "eab_kid": "", "eab_hmac": "",
	}}
	fake, client := newFake(t, seed)
	fake.noop = true // the fake keeps the seed
	r := newAccountResource().(*accountResource)
	r.client = client

	m := accountModel()
	resp := runCreate(t, r, accountResourceSchema(), &m)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "different values for")
	assert.Contains(t, detail, "name")
	assert.NotContains(t, detail, "hmac-secret-value", "secrets are never echoed")
	assert.NotContains(t, detail, "kid-1")

	var got accountResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, testID, got.Id.ValueString(), "the created object stays tracked")
	assert.Equal(t, "stale", got.Name.ValueString(), "state shows what is live")
}

func TestUpdateReadBackMismatchErrors(t *testing.T) {
	seed := map[string]map[string]any{"certificate": {
		"enabled": "1", "name": "fw.example.test", "description": "", "altNames": "a.example.test",
		"account": testAccount, "validationMethod": testVal, "restartActions": "", "keyLength": "key_ec256",
		"autoRenewal": "1", "renewInterval": "60",
	}}
	fake, client := newFake(t, seed)
	fake.noop = true
	r := newCertificateResource().(*certificateResource)
	r.client = client

	prior, planned := certificateModel(), certificateModel()
	planned.AltNames = strSet("a.example.test", "c.example.test")
	resp := runUpdate(t, r, certificateResourceSchema(), &prior, &planned)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "altNames")
	assert.Contains(t, detail, "enabled")
}

func TestReadNotFoundRemovesResource(t *testing.T) {
	ctx := context.Background()
	_, client := newFake(t, nil)
	r := newActionResource().(*actionResource)
	r.client = client
	s := actionResourceSchema()
	state := tfsdk.State{Schema: s}
	m := actionModel()
	require.False(t, state.Set(ctx, &m).HasError())
	resp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())
}

func TestCertificateRejectsUppercaseAltNames(t *testing.T) {
	r := newCertificateResource().(*certificateResource)
	s := certificateResourceSchema()
	for name, tt := range map[string]struct {
		alt     types.Set
		wantErr bool
	}{
		"lowercase":  {strSet("a.example.test"), false},
		"uppercase":  {strSet("A.example.test"), true},
		"mixed case": {strSet("a.example.test", "b.Example.test"), true},
		"empty":      {strSet(), false},
		"unset":      {types.SetNull(types.StringType), false},
		"unknown":    {types.SetUnknown(types.StringType), false},
	} {
		t.Run(name, func(t *testing.T) {
			m := certificateModel()
			m.AltNames = tt.alt
			st := tfsdk.State{Schema: s}
			require.False(t, st.Set(context.Background(), &m).HasError())
			resp := &resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: st.Raw}}, resp)
			assert.Equal(t, tt.wantErr, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		})
	}
}

func TestImportRequiresUUIDAndMakesNoAPICall(t *testing.T) {
	for kind, tt := range map[string]struct {
		r resource.ResourceWithImportState
		s schema.Schema
	}{
		"account":     {newAccountResource().(*accountResource), accountResourceSchema()},
		"validation":  {newValidationResource().(*validationResource), validationResourceSchema()},
		"action":      {newActionResource().(*actionResource), actionResourceSchema()},
		"certificate": {newCertificateResource().(*certificateResource), certificateResourceSchema()},
	} {
		// No client is configured, so any API call would panic.
		for id, wantErr := range map[string]bool{"": true, "fw.example.test": true, "not-a-uuid": true, testID: false} {
			resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: tt.s, Raw: emptyRaw(t, tt.s)}}
			tt.r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
			assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "%s %q: %v", kind, id, resp.Diagnostics)
			if !wantErr {
				var got types.String
				require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
				assert.Equal(t, id, got.ValueString())
			}
		}
	}
}
