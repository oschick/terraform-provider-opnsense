package wireguard

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// An update must post the peer's current servers back, or OPNsense detaches
// the peer from its instance.
func TestClientUpdateKeepsServers(t *testing.T) {
	var posted map[string]map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/wireguard/client/getClient/abc":
			_, _ = io.WriteString(w, `{"client":{"name":"old","servers":{"s1":{"value":"srv1","selected":0},"s2":{"value":"srv2","selected":1}}}}`)
		case "/api/wireguard/client/setClient/abc":
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &posted); err != nil {
				t.Errorf("body is not a wrapped object: %v", err)
			}
			_, _ = io.WriteString(w, `{"result":"saved"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)

	r := &clientResource{client: opnsense.NewClient(api.NewClient(api.Options{
		Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0),
	}))}

	ctx := context.Background()
	s := clientResourceSchema()
	state := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	diags := state.Set(ctx, &clientResourceModel{
		Enabled:       types.BoolValue(true),
		Name:          types.StringValue("new"),
		PublicKey:     types.StringValue("pk"),
		PSK:           types.StringValue(""),
		ServerAddress: types.StringValue(""),
		ServerPort:    types.Int64Value(-1),
		TunnelAddress: types.SetNull(types.StringType),
		KeepAlive:     types.Int64Value(-1),
		Id:            types.StringValue("abc"),
	})
	if diags.HasError() {
		t.Fatal(diags)
	}

	resp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: tfsdk.Plan{Schema: s, Raw: state.Raw}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if v := posted["client"]["servers"]; v != "s2" {
		t.Fatalf("update posted servers %v, want s2", v)
	}
	if v := posted["client"]["name"]; v != "new" {
		t.Fatalf("update posted name %v, want new", v)
	}
}
