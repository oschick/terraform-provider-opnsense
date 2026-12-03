package tailscale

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

func subnetModel() subnetResourceModel {
	return subnetResourceModel{Subnet: types.StringValue("192.0.2.0/24"), Description: types.StringValue("test net"), Id: types.StringValue(testID)}
}

func TestModelRoundTrips(t *testing.T) {
	for name, m := range map[string]subnetResourceModel{
		"all fields":            subnetModel(),
		"v6, empty description": {Subnet: types.StringValue("2001:db8::/32"), Description: types.StringValue(""), Id: types.StringValue(testID)},
	} {
		assert.Equal(t, &m, convertSubnetStructToSchema(convertSubnetSchemaToStruct(&m), testID), name)
	}
}

func TestSchemaShape(t *testing.T) {
	s := subnetResourceSchema()
	require.False(t, s.ValidateImplementation(context.Background()).HasError())
	sub := s.Attributes["subnet"].(schema.StringAttribute)
	assert.True(t, sub.IsRequired())
	assert.Empty(t, sub.PlanModifiers, "no RequiresReplace: core updates the subnet in place")
	assert.Len(t, sub.Validators, 1)
	desc := s.Attributes["description"].(schema.StringAttribute)
	assert.True(t, desc.IsOptional() && desc.IsComputed())
	assert.Nil(t, desc.Default)
	assert.Len(t, desc.PlanModifiers, 1)
}

type fakeCore struct {
	mu      sync.Mutex
	stored  map[string]any
	noop    bool
	failAdd bool
	failGet bool
	posts   []map[string]any
	paths   []string
}

func newFake(t *testing.T, seed map[string]any) (*fakeCore, opnsense.Client) {
	t.Helper()
	f := &fakeCore{stored: seed}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/tailscale/"), "/")
		switch {
		case parts[0] == "service":
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case parts[1] == "addSubnet" && f.failAdd, parts[1] == "getSubnet" && f.failGet:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"message":"boom"}`)
		case parts[1] == "addSubnet" || parts[1] == "setSubnet":
			body, _ := io.ReadAll(r.Body)
			var wrapped map[string]map[string]any
			require.NoError(t, json.Unmarshal(body, &wrapped))
			f.posts = append(f.posts, wrapped["subnet4"])
			if !f.noop {
				f.stored = wrapped["subnet4"]
			}
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+testID+`"}`)
		case parts[1] == "getSubnet":
			if f.stored == nil {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"subnet4": f.stored})
		case parts[1] == "delSubnet":
			f.stored = nil
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return f, opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)}))
}

func runCreate(t *testing.T, r *subnetResource, model *subnetResourceModel) *resource.CreateResponse {
	t.Helper()
	s := subnetResourceSchema()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(context.Background(), model).HasError())
	require.False(t, plan.SetAttribute(context.Background(), path.Root("id"), types.StringUnknown()).HasError())
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	return resp
}

func runUpdate(t *testing.T, r *subnetResource, prior, planned *subnetResourceModel) *resource.UpdateResponse {
	t.Helper()
	s := subnetResourceSchema()
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(context.Background(), planned).HasError())
	require.False(t, state.Set(context.Background(), prior).HasError())
	resp := &resource.UpdateResponse{State: state}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: state}, resp)
	return resp
}

func TestCreateUpdateDeleteRoundTrip(t *testing.T) {
	ctx := context.Background()
	core, client := newFake(t, nil)
	r := newSubnetResource().(*subnetResource)
	r.client = client

	m := subnetModel()
	resp := runCreate(t, r, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got subnetResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, m, got)
	assert.Equal(t, map[string]any{"subnet": "192.0.2.0/24", "description": "test net"}, core.posts[0])
	assert.Contains(t, core.paths, "POST /api/tailscale/service/reconfigure")

	planned := m
	planned.Subnet = types.StringValue("198.51.100.0/24")
	uresp := runUpdate(t, r, &m, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Contains(t, core.paths, "POST /api/tailscale/settings/setSubnet/"+testID)

	state := tfsdk.State{Schema: subnetResourceSchema()}
	require.False(t, state.Set(ctx, &m).HasError())
	dresp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, dresp)
	require.False(t, dresp.Diagnostics.HasError())
	assert.Contains(t, core.paths, "POST /api/tailscale/settings/delSubnet/"+testID)
}

func TestUnsetDescriptionTakesLiveValue(t *testing.T) {
	_, client := newFake(t, nil)
	r := newSubnetResource().(*subnetResource)
	r.client = client
	m := subnetModel()
	m.Description = types.StringUnknown()
	resp := runCreate(t, r, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	var got subnetResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, "", got.Description.ValueString())
	assert.False(t, got.Description.IsUnknown())
}

func TestCreateReadBackMismatchErrorsAndKeepsID(t *testing.T) {
	// OPNsense says "saved" but stores something else.
	fake, client := newFake(t, map[string]any{"subnet": "203.0.113.0/24", "description": "stale"})
	fake.noop = true
	r := newSubnetResource().(*subnetResource)
	r.client = client

	m := subnetModel()
	resp := runCreate(t, r, &m)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "different values for: subnet, description")
	assert.NotContains(t, detail, "192.0.2.0", "values are never echoed")
	assert.NotContains(t, detail, "stale")

	var got subnetResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, testID, got.Id.ValueString(), "the created subnet stays tracked")
	assert.Equal(t, "203.0.113.0/24", got.Subnet.ValueString(), "state shows what is live")
}

func TestUpdateReadBackMismatchErrors(t *testing.T) {
	fake, client := newFake(t, map[string]any{"subnet": "192.0.2.0/24", "description": "test net"})
	fake.noop = true
	r := newSubnetResource().(*subnetResource)
	r.client = client

	prior, planned := subnetModel(), subnetModel()
	planned.Subnet = types.StringValue("198.51.100.0/24")
	resp := runUpdate(t, r, &prior, &planned)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "different values for: subnet")
	assert.NotContains(t, detail, "198.51.100")
}

func TestReadNotFoundRemovesResource(t *testing.T) {
	_, client := newFake(t, nil)
	r := newSubnetResource().(*subnetResource)
	r.client = client
	state := tfsdk.State{Schema: subnetResourceSchema()}
	m := subnetModel()
	require.False(t, state.Set(context.Background(), &m).HasError())
	resp := &resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, resp)
	assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())
}

func TestImportRequiresUUIDAndMakesNoAPICall(t *testing.T) {
	r := newSubnetResource().(*subnetResource) // no client: any API call would panic
	s := subnetResourceSchema()
	for id, wantErr := range map[string]bool{"": true, "192.0.2.0/24": true, "not-a-uuid": true, testID: false} {
		resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
		assert.Equal(t, wantErr, resp.Diagnostics.HasError(), "%q: %v", id, resp.Diagnostics)
		if !wantErr {
			var got types.String
			require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &got).HasError())
			assert.Equal(t, id, got.ValueString())
		}
	}
}

func TestSubnetValidation(t *testing.T) {
	for name, tt := range map[string]struct {
		in      string
		wantErr bool
	}{
		"valid v4":                      {"192.0.2.0/24", false},
		"valid v4 host route":           {"192.0.2.7/32", false},
		"valid v6":                      {"2001:db8::/32", false},
		"valid v6 host route":           {"2001:db8::1/128", false},
		"host bits set":                 {"192.0.2.1/24", true},
		"v6 host bits set":              {"2001:db8::1/32", true},
		"any":                           {"any", true},
		"v4 default route":              {"0.0.0.0/0", true},
		"v6 default route":              {"::/0", true},
		"uppercase v6":                  {"2001:DB8::/32", true},
		"non-canonical v6":              {"2001:0db8:0:0::/32", true},
		"no prefix":                     {"192.0.2.0", true},
		"empty":                         {"", true},
		"leading zeros in v4 octets":    {"192.000.002.0/24", true},
		"4via6 range":                   {"fd7a:115c:a1e0:b1a::/64", true},
		"inside 4via6 range":            {"fd7a:115c:a1e0:b1a:1::/96", true},
		"supernet of 4via6 range":       {"fd7a:115c:a1e0::/48", true},
		"v6 zone":                       {"fe80::%eth0/64", true},
		"leading whitespace":            {" 10.0.0.0/8", true},
		"trailing whitespace":           {"10.0.0.0/8 ", true},
		"leading zero in prefix length": {"10.0.0.0/08", true},
		"v4-mapped v6":                  {"::ffff:192.0.2.0/120", false},
	} {
		t.Run(name, func(t *testing.T) {
			resp := &validator.StringResponse{}
			canonicalCIDR{}.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("subnet"), ConfigValue: types.StringValue(tt.in)}, resp)
			assert.Equal(t, tt.wantErr, resp.Diagnostics.HasError(), "%q: %v", tt.in, resp.Diagnostics)
		})
	}
	for _, v := range []types.String{types.StringNull(), types.StringUnknown()} {
		resp := &validator.StringResponse{}
		canonicalCIDR{}.ValidateString(context.Background(), validator.StringRequest{ConfigValue: v}, resp)
		assert.False(t, resp.Diagnostics.HasError())
	}
}

func TestCreateAddFailureLeavesNoState(t *testing.T) {
	fake, client := newFake(t, nil)
	fake.failAdd = true
	r := newSubnetResource().(*subnetResource)
	r.client = client
	m := subnetModel()
	resp := runCreate(t, r, &m)
	require.True(t, resp.Diagnostics.HasError())
	assert.True(t, resp.State.Raw.IsNull(), "no id, so nothing is tracked")
}

func TestCreateReadBackFailureKeepsSentValues(t *testing.T) {
	fake, client := newFake(t, nil)
	fake.failGet = true
	r := newSubnetResource().(*subnetResource)
	r.client = client
	m := subnetModel()
	resp := runCreate(t, r, &m)
	require.True(t, resp.Diagnostics.HasError())
	var got subnetResourceModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	assert.Equal(t, m, got, "state takes what was sent and keeps the id")
}
