package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/browningluke/opnsense-go/pkg/api"
)

// transport is the raw GET/POST access the resource needs. Both calls go
// through the library's global mutex.
type transport interface {
	get(ctx context.Context, endpoint string) (json.RawMessage, error)
	post(ctx context.Context, endpoint string, body map[string]any) (json.RawMessage, error)
}

type apiTransport struct{ client *api.Client }

func (t apiTransport) call(ctx context.Context, method, endpoint string, body map[string]any) (json.RawMessage, error) {
	var out json.RawMessage
	_, err := api.Call(t.client, ctx, api.RPCOpts{
		BaseEndpoint:   "/" + endpoint,
		Method:         method,
		BodyParameters: body,
	}, &out)
	return out, err
}

func (t apiTransport) get(ctx context.Context, endpoint string) (json.RawMessage, error) {
	return t.call(ctx, "GET", endpoint, nil)
}

func (t apiTransport) post(ctx context.Context, endpoint string, body map[string]any) (json.RawMessage, error) {
	return t.call(ctx, "POST", endpoint, body)
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// fetchLive reads the declared keys of one settings singleton.
func fetchLive(ctx context.Context, tr transport, path, modelKey string, values map[string]string) (map[string]liveValue, error) {
	body, err := tr.get(ctx, path+"/get")
	if err != nil {
		return nil, fmt.Errorf("read %s/get: %w", path, err)
	}
	return parseLiveModel(body, modelKey, sortedKeys(values))
}

// readValues returns the values for state: the configured string where it
// equals live, otherwise the live value.
func readValues(ctx context.Context, tr transport, path, modelKey string, values map[string]string) (map[string]string, error) {
	live, err := fetchLive(ctx, tr, path, modelKey, values)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(values))
	for key, configured := range values {
		if live[key].equalsConfigured(configured) {
			out[key] = configured
		} else {
			out[key] = live[key].String()
		}
	}
	return out, nil
}

// drift is one declared key whose live value differs from the planned one.
type drift struct{ key, live, planned string }

// planDrift lists the declared keys whose live value differs from the plan.
func planDrift(ctx context.Context, tr transport, path, modelKey string, values map[string]string) ([]drift, error) {
	live, err := fetchLive(ctx, tr, path, modelKey, values)
	if err != nil {
		return nil, err
	}
	var out []drift
	for _, key := range sortedKeys(values) {
		if !live[key].equalsConfigured(values[key]) {
			out = append(out, drift{key, live[key].String(), values[key]})
		}
	}
	return out, nil
}

// applyError reports that the settings were saved but an apply endpoint
// failed, so the change is not yet live.
type applyError struct{ err error }

func (e *applyError) Error() string { return e.err.Error() }
func (e *applyError) Unwrap() error { return e.err }

// writeValues writes the declared keys that differ from live, then calls the
// apply endpoints in order. It errors before any POST when a declared key is
// missing. When every key already matches it does nothing, unless
// applyPending is set: then it only calls the apply endpoints. A failing apply
// endpoint comes back as *applyError.
func writeValues(ctx context.Context, tr transport, path, modelKey string, values map[string]string, apply []string, applyPending bool) error {
	drifted, err := planDrift(ctx, tr, path, modelKey, values)
	if err != nil {
		return err
	}
	if len(drifted) == 0 && !applyPending {
		return nil
	}
	if len(drifted) > 0 {
		if err := postSet(ctx, tr, path, modelKey, drifted); err != nil {
			return err
		}
	}

	for _, endpoint := range apply {
		body, err := tr.post(ctx, endpoint, nil)
		if err != nil {
			return &applyError{fmt.Errorf("apply %s: %w", endpoint, err)}
		}
		if err := checkApplyResult(body); err != nil {
			return &applyError{fmt.Errorf("apply %s: %w", endpoint, err)}
		}
	}
	return nil
}

func postSet(ctx context.Context, tr transport, path, modelKey string, drifted []drift) error {
	changed := make(map[string]string, len(drifted))
	for _, d := range drifted {
		changed[d.key] = d.planned
	}
	payload, err := buildPayload(modelKey, changed)
	if err != nil {
		return err
	}

	body, err := tr.post(ctx, path+"/set", payload)
	if err != nil {
		return fmt.Errorf("write %s/set: %w", path, err)
	}
	return checkSetResult(body)
}
