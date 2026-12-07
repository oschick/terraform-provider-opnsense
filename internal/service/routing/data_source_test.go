package routing

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	dsGatewayID = "0a1b2c3d-0000-4000-8000-000000000010"
	dsOtherID   = "0a1b2c3d-0000-4000-8000-000000000011"
)

// searchGateway lists a stored gateway, a second stored gateway with the same
// name as a third, and the dynamic gateways: core fills uuid with the name.
const dsGatewaySearch = `{"rows":[
{"uuid":"` + dsGatewayID + `","name":"WWAN","descr":"mobile","interface":"opt2","ipprotocol":"inet","gateway":"192.0.2.1","disabled":false},
{"uuid":"` + dsOtherID + `","name":"DUP","descr":"","interface":"lan","ipprotocol":"inet","gateway":"192.0.2.2","disabled":false},
{"uuid":"0a1b2c3d-0000-4000-8000-000000000012","name":"DUP","descr":"","interface":"lan","ipprotocol":"inet","gateway":"192.0.2.3","disabled":false},
{"uuid":"WAN_SLAAC","name":"WAN_SLAAC","descr":"Interface WAN_SLAAC Gateway","interface":"wan","ipprotocol":"inet6","gateway":"fe80::1","disabled":true},
{"uuid":"Null4","name":"Null4","descr":"","interface":"","ipprotocol":"inet","gateway":"","disabled":false}
],"rowCount":5}`

const dsGatewayGet = `{"gateway_item":{"name":"WWAN","descr":"mobile",
"interface":{"opt2":{"value":"WWAN","selected":1},"wan":{"value":"WAN","selected":0}},
"ipprotocol":{"inet":{"value":"IPv4","selected":1},"inet6":{"value":"IPv6","selected":0}},
"gateway":"192.0.2.1","disabled":"0","defaultgw":"0","fargw":"0","monitor_disable":"1","priority":"255","weight":"1"}}`

func dsClient(t *testing.T, gatewaySearch, groupSearch string) opnsense.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/routing/settings/searchGateway":
			_, _ = io.WriteString(w, gatewaySearch)
		case "/api/routing/settings/getGateway/" + dsGatewayID:
			_, _ = io.WriteString(w, dsGatewayGet)
		case "/api/routing/group_settings/search":
			_, _ = io.WriteString(w, groupSearch)
		case "/api/routing/group_settings/get/" + testGroupID:
			_, _ = io.WriteString(w, liveGroup)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return opnsense.NewClient(api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)}))
}

// configOf builds a config holding only the model's set values.
func configOf(t *testing.T, s dschema.Schema, model any) tfsdk.Config {
	t.Helper()
	st := tfsdk.State{Schema: s}
	require.False(t, st.Set(context.Background(), model).HasError())
	return tfsdk.Config{Schema: s, Raw: st.Raw}
}

func TestLookupSchemasValid(t *testing.T) {
	ctx := context.Background()
	for _, ds := range []datasource.DataSource{newGatewayDataSource(), newGatewayGroupDataSource()} {
		var resp datasource.SchemaResponse
		ds.Schema(ctx, datasource.SchemaRequest{}, &resp)
		require.False(t, resp.Diagnostics.HasError())
		assert.False(t, resp.Schema.ValidateImplementation(ctx).HasError())
		assert.True(t, resp.Schema.Attributes["name"].IsRequired())
		assert.True(t, resp.Schema.Attributes["id"].IsComputed())
	}
}

func TestGatewayDataSourceLookup(t *testing.T) {
	d := &gatewayDataSource{client: dsClient(t, dsGatewaySearch, "")}
	ctx := context.Background()

	t.Run("stored gateway", func(t *testing.T) {
		got, err := d.lookup(ctx, "WWAN")
		require.NoError(t, err)
		assert.Equal(t, dsGatewayID, got.Id.ValueString())
		assert.Equal(t, "opt2", got.Interface.ValueString())
		assert.Equal(t, int64(255), got.Priority.ValueInt64())
		assert.True(t, got.MonitorDisable.ValueBool())
	})
	t.Run("dynamic gateway without uuid", func(t *testing.T) {
		got, err := d.lookup(ctx, "WAN_SLAAC")
		require.NoError(t, err)
		assert.True(t, got.Id.IsNull())
		assert.Equal(t, "wan", got.Interface.ValueString())
		assert.Equal(t, "inet6", got.IPProtocol.ValueString())
		assert.True(t, got.Disabled.ValueBool())
		assert.True(t, got.Priority.IsNull())
	})
	t.Run("not found", func(t *testing.T) {
		_, err := d.lookup(ctx, "WAN_GW")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no gateway named "WAN_GW"`)
	})
	t.Run("name match is exact", func(t *testing.T) {
		_, err := d.lookup(ctx, "wwan")
		require.Error(t, err)
	})
	t.Run("duplicate", func(t *testing.T) {
		_, err := d.lookup(ctx, "DUP")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "2 gateways named")
	})
}

// The model must fit the data source schema, for stored and dynamic gateways.
func TestGatewayDataSourceReadSetsState(t *testing.T) {
	d := &gatewayDataSource{client: dsClient(t, dsGatewaySearch, "")}
	ctx := context.Background()
	var sr datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &sr)

	for _, name := range []string{"WWAN", "Null4"} {
		cfg := configOf(t, sr.Schema, &gatewayResourceModel{Name: types.StringValue(name)})
		resp := datasource.ReadResponse{State: tfsdk.State{Schema: sr.Schema}}
		d.Read(ctx, datasource.ReadRequest{Config: cfg}, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%s: %v", name, resp.Diagnostics)
	}
}

const dsGroupSearch = `{"rows":[
{"uuid":"` + testGroupID + `","name":"WAN_GW_Group","item":"WAN_GW,WAN2_GW","item2":"LTE_GW","item3":"","item4":"","item5":""},
{"uuid":"0a1b2c3d-0000-4000-8000-000000000020","name":"TWICE","item":"A","item2":"","item3":"","item4":"","item5":""},
{"uuid":"0a1b2c3d-0000-4000-8000-000000000021","name":"TWICE","item":"B","item2":"","item3":"","item4":"","item5":""}
],"rowCount":3}`

func TestGatewayGroupDataSourceLookup(t *testing.T) {
	d := &gatewayGroupDataSource{client: dsClient(t, "", dsGroupSearch)}
	ctx := context.Background()

	t.Run("tiers come from the search row", func(t *testing.T) {
		got, err := d.lookup(ctx, "WAN_GW_Group")
		require.NoError(t, err)
		want := baseGroupModel(t)
		assert.Equal(t, testGroupID, got.Id.ValueString())
		assert.True(t, want.Members.Equal(got.Members), "members %s", got.Members)
		assert.Equal(t, "downloss", got.Trigger.ValueString())
	})
	t.Run("not found", func(t *testing.T) {
		_, err := d.lookup(ctx, "Missing")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no gateway group named "Missing"`)
	})
	t.Run("duplicate", func(t *testing.T) {
		_, err := d.lookup(ctx, "TWICE")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "2 gateway groups named")
	})
	t.Run("read sets state", func(t *testing.T) {
		var sr datasource.SchemaResponse
		d.Schema(ctx, datasource.SchemaRequest{}, &sr)
		cfg := configOf(t, sr.Schema, &gatewayGroupResourceModel{Name: types.StringValue("WAN_GW_Group"), Members: types.SetNull(types.ObjectType{AttrTypes: gatewayGroupMemberTypes})})
		resp := datasource.ReadResponse{State: tfsdk.State{Schema: sr.Schema}}
		d.Read(ctx, datasource.ReadRequest{Config: cfg}, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	})
}
