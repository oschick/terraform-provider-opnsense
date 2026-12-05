package quagga

import (
	"encoding/json"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/quagga"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The area of an interface or network is a model relation keyed by the UUID of
// an area item: it is posted as that UUID and read back from the option map.
const areaUUID = "5bc7c1a5-7c1e-4a49-8d6a-0d1f4a0c1f10"

const areaOptionMap = `{"` + areaUUID + `":{"value":"0.0.0.1","selected":1},"other":{"value":"0.0.0.2","selected":0}}`

func areaPayload(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	area, ok := m["area"].(string)
	require.True(t, ok)
	return area
}

func TestOSPFInterfaceAreaReference(t *testing.T) {
	m := &ospfInterfaceResourceModel{Area: types.StringValue(areaUUID)}
	st, err := convertOSPFInterfaceSchemaToStruct(m)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, areaPayload(t, st))

	var live quagga.OSPFInterface
	require.NoError(t, json.Unmarshal([]byte(`{"area":`+areaOptionMap+`}`), &live))
	back, err := convertOSPFInterfaceStructToSchema(&live)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, back.Area.ValueString())
}

func TestOSPFNetworkAreaReference(t *testing.T) {
	m := &ospfNetworkResourceModel{Area: types.StringValue(areaUUID)}
	st, err := convertOSPFNetworkSchemaToStruct(m)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, areaPayload(t, st))

	var live quagga.OSPFNetwork
	require.NoError(t, json.Unmarshal([]byte(`{"area":`+areaOptionMap+`}`), &live))
	back, err := convertOSPFNetworkStructToSchema(&live)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, back.Area.ValueString())
}

func TestOSPF6InterfaceAreaReference(t *testing.T) {
	m := &ospf6InterfaceResourceModel{Area: types.StringValue(areaUUID)}
	st, err := convertOSPF6InterfaceSchemaToStruct(m)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, areaPayload(t, st))

	var live quagga.OSPF6Interface
	require.NoError(t, json.Unmarshal([]byte(`{"area":`+areaOptionMap+`}`), &live))
	back, err := convertOSPF6InterfaceStructToSchema(&live)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, back.Area.ValueString())
}

func TestOSPF6NetworkAreaReference(t *testing.T) {
	m := &ospf6NetworkResourceModel{Area: types.StringValue(areaUUID)}
	st, err := convertOSPF6NetworkSchemaToStruct(m)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, areaPayload(t, st))

	var live quagga.OSPF6Network
	require.NoError(t, json.Unmarshal([]byte(`{"area":`+areaOptionMap+`}`), &live))
	back, err := convertOSPF6NetworkStructToSchema(&live)
	require.NoError(t, err)
	assert.Equal(t, areaUUID, back.Area.ValueString())
}

func TestOSPFInterfaceNoAreaReadsEmpty(t *testing.T) {
	var live quagga.OSPFInterface
	require.NoError(t, json.Unmarshal([]byte(`{"area":{"x":{"value":"0.0.0.1","selected":0}}}`), &live))
	back, err := convertOSPFInterfaceStructToSchema(&live)
	require.NoError(t, err)
	assert.Equal(t, "", back.Area.ValueString())
}
