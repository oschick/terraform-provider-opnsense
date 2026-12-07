package dhcrelay

import (
	"encoding/json"
	"testing"

	dhcrelaylib "github.com/browningluke/opnsense-go/pkg/dhcrelay"
	"github.com/stretchr/testify/require"
)

func mustDestination(t *testing.T, body string) *dhcrelaylib.Destination {
	t.Helper()
	var d dhcrelaylib.Destination
	require.NoError(t, json.Unmarshal([]byte(body), &d))
	return &d
}
