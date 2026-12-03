package tools

import "testing"

func TestIsUUID(t *testing.T) {
	for s, want := range map[string]bool{
		"0a1b2c3d-0000-4000-8000-000000000001": true,
		"":                                     false,
		"$HOST":                                false,
		"0a1b2c3d-0000-4000-8000-00000000000":  false,
		"0a1b2c3d-0000-4000-8000-00000000000g": false,
	} {
		if got := IsUUID(s); got != want {
			t.Errorf("IsUUID(%q) = %v, want %v", s, got, want)
		}
	}
}
