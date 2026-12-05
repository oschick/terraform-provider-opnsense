package auth

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/stretchr/testify/require"
)

// fakeCore is an httptest stand-in for core's auth API (stable/26.7). Like
// setNodes(), a write changes only the posted keys; a posted
// group_memberships toggles only that user in each group's member list, as
// UserController::setBaseHook does. List fields come back as selected maps.
type fakeCore struct {
	mu     sync.Mutex
	users  map[string]map[string]string // uuid -> fields, incl. uid and scope
	groups map[string]map[string]string // uuid -> fields, incl. gid, scope and member (uids)
	noop   bool                         // answer "saved" without storing
	posts  []post
	nextID int
}

type post struct {
	path string
	body map[string]any
}

func (f *fakeCore) writes() []string {
	var out []string
	for _, p := range f.posts {
		out = append(out, p.path)
	}
	return out
}

func newFake(t *testing.T) (*fakeCore, *api.Client, opnsense.Client) {
	t.Helper()
	f := &fakeCore{users: map[string]map[string]string{}, groups: map[string]map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.mu.Lock()
		defer f.mu.Unlock()
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/auth/"), "/")
		kind, action, id := parts[0], parts[1], ""
		if len(parts) > 2 {
			id = parts[2]
		}
		store := f.users
		if kind == "group" {
			store = f.groups
		}
		var body map[string]map[string]any
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 0 {
				require.NoError(t, json.Unmarshal(raw, &body))
			}
			f.posts = append(f.posts, post{path: r.URL.Path, body: body[kind]})
		}
		switch {
		case kind == "user" && action == "search":
			var rows []map[string]string
			for uuid, u := range f.users {
				rows = append(rows, map[string]string{"uuid": uuid, "uid": u["uid"], "name": u["name"], "scope": u["scope"], "otp_seed": "never-read"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"rows": rows, "rowCount": len(rows)})
		case kind == "group" && action == "search":
			var rows []map[string]string
			for uuid, g := range f.groups {
				rows = append(rows, map[string]string{"uuid": uuid, "gid": g["gid"], "name": g["name"], "scope": g["scope"]})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"rows": rows, "rowCount": len(rows)})
		case action == "get":
			rec, ok := store[id]
			if !ok {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{kind: f.render(kind, rec)})
		case action == "add" || action == "set":
			if action == "add" {
				f.nextID++
				id = fmt.Sprintf("0a1b2c3d-0000-4000-8000-%012d", f.nextID)
			}
			if !f.noop {
				f.apply(kind, id, body[kind], action == "add")
			}
			_, _ = io.WriteString(w, `{"result":"saved","uuid":"`+id+`"}`)
		case action == "del":
			delete(store, id)
			_, _ = io.WriteString(w, `{"result":"deleted"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	c := api.NewClient(api.Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(io.Discard, "", 0)})
	return f, c, opnsense.NewClient(c)
}

func (f *fakeCore) apply(kind, id string, posted map[string]any, add bool) {
	store := f.users
	if kind == "group" {
		store = f.groups
	}
	rec := store[id]
	if add {
		rec = map[string]string{"scope": "user"}
		if kind == "user" {
			rec["uid"] = fmt.Sprint(2000 + f.nextID)
		} else {
			rec["gid"] = fmt.Sprint(2000 + f.nextID)
		}
		store[id] = rec
	}
	for k, v := range posted {
		s, _ := v.(string)
		switch {
		case k == "scrambled_password": // volatile
		case k == "password":
			if s != "" {
				rec["password_hash"] = "$hash"
			}
		case k == "group_memberships":
			want := map[string]bool{}
			for _, gid := range split(s) {
				want[gid] = true
			}
			for _, g := range f.groups {
				members := split(g["member"])
				in := contains(members, rec["uid"])
				if in && !want[g["gid"]] {
					members = remove(members, rec["uid"])
				} else if !in && want[g["gid"]] {
					members = append(members, rec["uid"])
				}
				g["member"] = strings.Join(members, ",")
			}
		default:
			rec[k] = s
		}
	}
}

func (f *fakeCore) render(kind string, rec map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range rec {
		out[k] = v
	}
	delete(out, "password_hash")
	if kind == "user" {
		out["password"] = "" // UpdateOnlyTextField
		var gids []string
		for _, g := range f.groups {
			if contains(split(g["member"]), rec["uid"]) {
				gids = append(gids, g["gid"])
			}
		}
		out["group_memberships"] = selected(gids)
		out["otp_seed"] = "never-read"
		return out
	}
	out["priv"] = selected(split(rec["priv"]))
	out["member"] = selected(split(rec["member"]))
	// NetworkField with AsList returns the raw value split, including an empty entry.
	nets := map[string]any{}
	for _, n := range strings.Split(rec["source_networks"], ",") {
		nets[n] = map[string]any{"value": n, "selected": 1}
	}
	out["source_networks"] = nets
	return out
}

func selected(keys []string) any {
	if len(keys) == 0 {
		return []string{}
	}
	m := map[string]any{}
	for _, k := range keys {
		m[k] = map[string]any{"value": "label " + k, "selected": 1}
	}
	m["unselected"] = map[string]any{"value": "x", "selected": 0}
	return m
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func remove(list []string, v string) []string {
	var out []string
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
