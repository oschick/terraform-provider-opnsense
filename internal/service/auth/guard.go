package auth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/auth"
	"github.com/browningluke/opnsense-go/pkg/errs"
)

// The lockout guard runs against live data before every create, update,
// delete and import of a user or group. It refuses:
//   - users and groups with scope "system", the user with uid 0 and the
//     group "admins";
//   - the users named in the provider's protected_users, any user sharing a
//     uid with one of them, and a planned user name that is protected;
//   - any group one of the protected users is a member of, so its privileges
//     and source networks cannot be narrowed under them;
//   - a user membership in a system-scope group (admins, gid 1999): admin
//     membership stays manual.
//
// Protected users are resolved by name on every write, so an import by UUID
// or a rename on the firewall cannot slip past the guard. Every write fails
// unless each protected name resolves to exactly one live user.

const (
	adminsGroup = "admins"
	adminsGID   = "1999"
)

var errGone = errors.New("object not found")

// protectedUsers holds the provider's protected_users per API client. The
// provider configures one client per provider block, so aliases keep their
// own list.
var protectedUsers sync.Map // *api.Client -> map[string]bool

// SetProtectedUsers records the protected_users of the provider that owns c.
func SetProtectedUsers(c *api.Client, names []string) {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	protectedUsers.Store(c, set)
}

// protectedFor fails closed: without protected_users no auth write runs.
func protectedFor(c *api.Client) (map[string]bool, error) {
	v, ok := protectedUsers.Load(c)
	if !ok {
		return nil, errors.New("the provider's protected_users is not set; " +
			"list the users OPNsense automation logs in with before managing users or groups")
	}
	return v.(map[string]bool), nil
}

type guard struct {
	ctl       *auth.Controller
	protected map[string]bool
}

func newGuard(c *api.Client, ctl *auth.Controller) (*guard, error) {
	protected, err := protectedFor(c)
	if err != nil {
		return nil, err
	}
	return &guard{ctl: ctl, protected: protected}, nil
}

// users lists every user and the uids of the protected ones. It fails unless
// every protected name resolves to exactly one live user with a uid.
func (g *guard) users(ctx context.Context) ([]auth.UserSearchRow, map[string]string, error) {
	res, err := g.ctl.UserSearch(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("lockout guard: listing users: %w", err)
	}
	uids := map[string]string{} // uid -> protected user name
	found := map[string]int{}
	for _, row := range res.Rows {
		if g.protected[row.Name] && row.UserId != "" {
			uids[row.UserId] = row.Name
			found[row.Name]++
		}
	}
	var bad []string
	for name := range g.protected {
		if found[name] != 1 {
			bad = append(bad, fmt.Sprintf("%q (%d live users)", name, found[name]))
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return nil, nil, fmt.Errorf("lockout guard: protected_users must each name exactly one live user: %s; refusing every write", strings.Join(bad, ", "))
	}
	return res.Rows, uids, nil
}

// checkMemberships refuses group IDs of system-scope groups, resolved live.
func (g *guard) checkMemberships(ctx context.Context, gids []string) error {
	if len(gids) == 0 {
		return nil
	}
	want := map[string]bool{}
	for _, gid := range gids {
		if gid == adminsGID {
			return refuse("group_memberships has gid %s (admins); admin membership is manual", gid)
		}
		want[gid] = true
	}
	res, err := g.ctl.GroupSearch(ctx)
	if err != nil {
		return fmt.Errorf("lockout guard: listing groups: %w", err)
	}
	for _, row := range res.Rows {
		if want[row.GroupId] && (row.Scope == "system" || row.Name == adminsGroup) {
			return refuse("group_memberships has gid %s (%s, scope %s); system group membership is manual", row.GroupId, row.Name, row.Scope)
		}
	}
	return nil
}

// checkUser guards a write to the user with UUID id ("" for a create) that
// will carry the name planned and the group IDs gids ("" and nil when the
// write posts neither, i.e. delete and import). It returns errGone when id
// does not exist.
func (g *guard) checkUser(ctx context.Context, id, planned string, gids []string) error {
	if g.protected[planned] {
		return refuse("user %q is in protected_users", planned)
	}
	rows, protectedUIDs, err := g.users(ctx)
	if err != nil {
		return err
	}
	if err := g.checkMemberships(ctx, gids); err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	for _, row := range rows {
		if row.Id != id {
			continue
		}
		switch {
		case row.Scope == "system":
			return refuse("user %q has scope system", row.Name)
		case row.UserId == "0":
			return refuse("user %q has uid 0", row.Name)
		case g.protected[row.Name]:
			return refuse("user %q is in protected_users", row.Name)
		case protectedUIDs[row.UserId] != "":
			return refuse("user %q shares uid %s with protected user %q", row.Name, row.UserId, protectedUIDs[row.UserId])
		}
		return nil
	}
	return errGone
}

// checkGroup guards a write to the group with UUID id ("" for a create) that
// will carry the name planned. It returns errGone when id does not exist.
func (g *guard) checkGroup(ctx context.Context, id, planned string) error {
	if planned == adminsGroup {
		return refuse("group %q is the administrators group", planned)
	}
	_, protectedUIDs, err := g.users(ctx)
	if err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	live, err := g.ctl.GetGroupIdentity(ctx, id)
	if err != nil {
		var notFound *errs.NotFoundError
		if errors.As(err, &notFound) {
			return errGone
		}
		return fmt.Errorf("lockout guard: reading group: %w", err)
	}
	switch {
	case live.Scope == "system":
		return refuse("group %q has scope system", live.Name)
	case live.Name == adminsGroup:
		return refuse("group %q is the administrators group", live.Name)
	}
	var members []string
	for _, uid := range live.Member {
		if name := protectedUIDs[uid]; name != "" {
			members = append(members, name)
		}
	}
	if len(members) > 0 {
		sort.Strings(members)
		return refuse("group %q has protected members: %s", live.Name, strings.Join(members, ", "))
	}
	return nil
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("lockout guard: "+format+"; refusing to write it", args...)
}
