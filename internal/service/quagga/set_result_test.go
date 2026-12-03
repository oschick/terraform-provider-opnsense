package quagga

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckSetResult(t *testing.T) {
	assert.NoError(t, checkSetResult("saved", nil))

	err := checkSetResult("failed", map[string]interface{}{"bgp.asnumber": "must be numeric"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must be numeric")

	err = checkSetResult("failed", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed")

	assert.Error(t, checkSetResult("", nil))
}
