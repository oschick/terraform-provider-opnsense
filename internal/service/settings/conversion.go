package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// liveValue is one model node as the GET endpoint reports it.
type liveValue struct {
	// isList is true for option maps and arrays of options (list and
	// dropdown fields); selected then holds the selected option keys in the
	// stored order.
	isList   bool
	selected []string
	// scalar is the node's text for every other field type.
	scalar string
}

// String renders the live value the way it is written back: list fields as
// comma-separated keys in stored order.
func (v liveValue) String() string {
	if v.isList {
		return strings.Join(v.selected, ",")
	}
	return v.scalar
}

// splitList splits a configured comma-separated value into its items.
func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// equalsConfigured reports whether the configured string denotes the live
// value. A list field compares as a set, so the order never shows as a diff;
// every other field compares as a string.
func (v liveValue) equalsConfigured(configured string) bool {
	if !v.isList {
		return v.scalar == configured
	}
	want := map[string]struct{}{}
	for _, item := range splitList(configured) {
		want[item] = struct{}{}
	}
	have := map[string]struct{}{}
	for _, item := range v.selected {
		have[item] = struct{}{}
	}
	if len(want) != len(have) {
		return false
	}
	for item := range want {
		if _, ok := have[item]; !ok {
			return false
		}
	}
	return true
}

func isTruthy(raw json.RawMessage) bool {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	switch strings.ToLower(s) {
	case "", "0", "false", "null":
		return false
	}
	return true
}

// optionSelected reports whether an option entry is selected and whether it
// has the option shape at all.
func optionSelected(raw json.RawMessage) (selected, isOption bool) {
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return false, false
	}
	sel, ok := entry["selected"]
	if !ok {
		return false, false
	}
	return isTruthy(sel), true
}

// parseLive classifies one model node. Option maps keep the order OPNsense
// stored them in, which json.Unmarshal into a Go map would lose.
func parseLive(raw json.RawMessage) (liveValue, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return liveValue{}, fmt.Errorf("empty node")
	}
	switch raw[0] {
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return liveValue{}, err
		}
		return liveValue{scalar: s}, nil
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return liveValue{}, err
		}
		v := liveValue{isList: true, selected: []string{}}
		for i, item := range items {
			sel, isOption := optionSelected(item)
			if !isOption {
				return liveValue{}, fmt.Errorf("array element %d is not an option", i)
			}
			if sel {
				v.selected = append(v.selected, fmt.Sprint(i))
			}
		}
		return v, nil
	case '{':
		dec := json.NewDecoder(bytes.NewReader(raw))
		if _, err := dec.Token(); err != nil {
			return liveValue{}, err
		}
		v := liveValue{isList: true, selected: []string{}}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return liveValue{}, err
			}
			var entry json.RawMessage
			if err := dec.Decode(&entry); err != nil {
				return liveValue{}, err
			}
			sel, isOption := optionSelected(entry)
			if !isOption {
				return liveValue{}, fmt.Errorf("node is a container, not a field (entry %q is not an option)", keyTok)
			}
			if sel {
				v.selected = append(v.selected, keyTok.(string))
			}
		}
		return v, nil
	case 'n':
		return liveValue{}, nil
	default:
		// number or boolean: keep the literal text
		return liveValue{scalar: string(raw)}, nil
	}
}

// lookupNode walks a dotted key through the model's nested objects.
func lookupNode(model map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	current := model
	parts := strings.Split(key, ".")
	for i, part := range parts {
		node, ok := current[part]
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return node, true
		}
		var next map[string]json.RawMessage
		if err := json.Unmarshal(node, &next); err != nil {
			return nil, false
		}
		current = next
	}
	return nil, false
}

// parseLiveModel extracts the declared keys from a GET response body. A
// declared key that the live model does not have is an error naming it.
func parseLiveModel(body json.RawMessage, modelKey string, keys []string) (map[string]liveValue, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, fmt.Errorf("unexpected response: %w", err)
	}
	rawModel, ok := top[modelKey]
	if !ok {
		return nil, fmt.Errorf("response has no model key %q", modelKey)
	}
	var model map[string]json.RawMessage
	if err := json.Unmarshal(rawModel, &model); err != nil {
		return nil, fmt.Errorf("model key %q is not an object: %w", modelKey, err)
	}

	live := make(map[string]liveValue, len(keys))
	var missing []string
	for _, key := range keys {
		node, ok := lookupNode(model, key)
		if !ok {
			missing = append(missing, key)
			continue
		}
		v, err := parseLive(node)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", key, err)
		}
		live[key] = v
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("keys not in the live model %q: %s", modelKey, strings.Join(missing, ", "))
	}
	return live, nil
}

// buildPayload nests dotted keys under the model key, the shape the set
// endpoint expects.
func buildPayload(modelKey string, values map[string]string) (map[string]any, error) {
	model := map[string]any{}
	for key, value := range values {
		parts := strings.Split(key, ".")
		current := model
		for _, part := range parts[:len(parts)-1] {
			next, ok := current[part].(map[string]any)
			if !ok {
				if _, taken := current[part]; taken {
					return nil, fmt.Errorf("key %q conflicts with another declared key", key)
				}
				next = map[string]any{}
				current[part] = next
			}
			current = next
		}
		last := parts[len(parts)-1]
		if _, taken := current[last]; taken {
			return nil, fmt.Errorf("key %q conflicts with another declared key", key)
		}
		current[last] = value
	}
	return map[string]any{modelKey: model}, nil
}

// checkSetResult turns a failed Set call into an error carrying the API's
// validation text. Most controllers answer {"result":"saved"}; core/firmware
// answers {"status":"ok"} and reports a failure as {"status":"failure",
// "status_msg":[...]}.
func checkSetResult(body json.RawMessage) error {
	var resp struct {
		Result      string         `json:"result"`
		Status      string         `json:"status"`
		Validations map[string]any `json:"validations"`
		StatusMsg   []string       `json:"status_msg"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("unexpected set response: %w", err)
	}
	if resp.Result == "saved" || resp.Status == "ok" {
		return nil
	}
	if len(resp.StatusMsg) > 0 {
		return fmt.Errorf("OPNsense did not save the settings (status: %q): %s", resp.Status, strings.Join(resp.StatusMsg, "; "))
	}
	if len(resp.Validations) == 0 {
		return fmt.Errorf("OPNsense did not save the settings (result: %q)", resp.Result)
	}
	text, _ := json.Marshal(resp.Validations)
	return fmt.Errorf("OPNsense did not save the settings (result: %q): %s", resp.Result, text)
}

// checkApplyResult accepts the answers OPNsense service controllers give:
// {"status":"ok"} in any case, or {"result":"..."} that names no failure.
// Anything else is an error carrying the body.
func checkApplyResult(body json.RawMessage) error {
	var resp struct {
		Status *string `json:"status"`
		Result *string `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err == nil {
		switch {
		case resp.Status != nil:
			if strings.EqualFold(strings.TrimSpace(*resp.Status), "ok") {
				return nil
			}
		case resp.Result != nil:
			r := strings.ToLower(*resp.Result)
			if !strings.Contains(r, "fail") && !strings.Contains(r, "error") {
				return nil
			}
		}
	}
	return fmt.Errorf("unexpected apply response: %s", bytes.TrimSpace(body))
}
