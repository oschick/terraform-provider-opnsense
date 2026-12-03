package quagga

import (
	"encoding/json"
	"fmt"
)

// checkSetResult turns a failed singleton Set call into an error carrying the
// API's validation text. The Set endpoint answers HTTP 200 with
// result "failed" when validation rejects the payload; the caller must not
// reconfigure in that case.
func checkSetResult(result string, validations map[string]interface{}) error {
	if result == "saved" {
		return nil
	}
	if len(validations) == 0 {
		return fmt.Errorf("OPNsense did not save the settings (result: %q)", result)
	}
	text, err := json.Marshal(validations)
	if err != nil {
		text = []byte(fmt.Sprint(validations))
	}
	return fmt.Errorf("OPNsense did not save the settings (result: %q): %s", result, text)
}
