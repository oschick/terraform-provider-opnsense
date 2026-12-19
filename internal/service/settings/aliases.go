package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

// aliasListEndpoint lists the network aliases from the same alias cache
// (Alias::getCachedData) that firewall rule validation checks a source or
// destination against, dynamic aliases included.
const aliasListEndpoint = "firewall/filter/listNetworkSelectOptions"

// aliasNamePattern accepts firewall alias names, including the `__` prefix of
// dynamic aliases; pf table names are at most 31 characters.
var aliasNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,31}$`)

var (
	// aliasSettle is how long after an apply the next re-apply waits: configd
	// caches an action's answer for up to 60 s (cache_ttl), so an alias
	// source read in that window may still answer from before the apply.
	aliasSettle = 61 * time.Second
	// aliasWaitTimeout bounds the whole wait.
	aliasWaitTimeout = 5 * time.Minute
)

// missingAliases returns the names the firewall does not list as network
// aliases, in the given order.
func missingAliases(ctx context.Context, tr transport, names []string) ([]string, error) {
	body, err := tr.get(ctx, aliasListEndpoint)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", aliasListEndpoint, err)
	}
	var resp struct {
		Aliases struct {
			Items json.RawMessage `json:"items"`
		} `json:"aliases"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse %s: %w", aliasListEndpoint, err)
	}
	// PHP encodes an empty map as [], so anything but an object means none.
	items := map[string]json.RawMessage{}
	_ = json.Unmarshal(resp.Aliases.Items, &items)
	var missing []string
	for _, name := range names {
		if _, ok := items[name]; !ok {
			missing = append(missing, name)
		}
	}
	return missing, nil
}

// waitForAliases checks that every name is a usable network alias. While one
// is missing it waits until aliasSettle has passed since the last apply,
// calls the apply endpoints again (an apply that registers dynamic aliases
// flushes the alias cache) and checks again, until aliasWaitTimeout. lastApply
// is when the last apply finished.
func waitForAliases(ctx context.Context, tr transport, names, apply []string, lastApply time.Time) error {
	deadline := time.Now().Add(aliasWaitTimeout)
	for {
		missing, err := missingAliases(ctx, tr, names)
		if err != nil {
			return err
		}
		if len(missing) == 0 {
			return nil
		}
		next := lastApply.Add(aliasSettle)
		if next.After(deadline) {
			return fmt.Errorf("the firewall does not list the network aliases %q after %s; a rule naming one would fail. "+
				"For a dynamic alias, check that its source works: for example the feed's API key and licence, and the route to the feed",
				missing, aliasWaitTimeout)
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if err := callApply(ctx, tr, apply); err != nil {
			// Not an *applyError: the values are applied; the alias wait failed.
			return fmt.Errorf("re-apply while waiting for aliases %q: %v", missing, err)
		}
		lastApply = time.Now()
	}
}
