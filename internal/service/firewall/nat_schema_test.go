package firewall

import (
	"testing"

	opnfirewall "github.com/browningluke/opnsense-go/pkg/firewall"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"
)

func TestNATStaticPortRoundTrip(t *testing.T) {
	data := &natResourceModel{
		Enabled:     types.BoolValue(true),
		DisableNAT:  types.BoolValue(false),
		Sequence:    types.Int64Value(10),
		Interface:   types.StringValue("wan"),
		IPProtocol:  types.StringValue("inet"),
		Protocol:    types.StringValue("any"),
		Source:      &firewallLocation{Net: types.StringValue("any"), Port: types.StringValue(""), Invert: types.BoolValue(false)},
		Destination: &firewallLocation{Net: types.StringValue("any"), Port: types.StringValue(""), Invert: types.BoolValue(false)},
		Target:      &firewallTarget{IP: types.StringValue("wanip"), Port: types.StringValue("")},
		StaticPort:  types.BoolValue(true),
		Log:         types.BoolValue(false),
	}

	result, err := convertNATSchemaToStruct(data)
	require.NoError(t, err)
	require.Equal(t, "1", result.StaticNATPort)

	back, err := convertNATStructToSchema(result)
	require.NoError(t, err)
	require.True(t, back.StaticPort.ValueBool())

	data.StaticPort = types.BoolValue(false)
	result, err = convertNATSchemaToStruct(data)
	require.NoError(t, err)
	require.Equal(t, "0", result.StaticNATPort)

	// An empty API value (field absent) reads back as false.
	back, err = convertNATStructToSchema(&opnfirewall.NAT{})
	require.NoError(t, err)
	require.False(t, back.StaticPort.ValueBool())
}
