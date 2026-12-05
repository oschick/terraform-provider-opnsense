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
//     and source networks cannot be narrowed under them.
//
// Protected users are resolved by name on every write, so an import by UUID
// or a rename on the firewall cannot slip past the guard.

const adminsGroup = "admins"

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

// users lists every user and the uids of the protected ones.
func (g *guard) users(ctx context.Context) ([]auth.UserSearchRow, map[string]string, error) {
	res, err := g.ctl.UserSearch(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("lockout guard: listing users: %w", err)
	}
	uids := map[string]string{} // uid -> protected user name
	for _, row := range res.Rows {
		if g.protected[row.Name] && row.UserId != "" {
			uids[row.UserId] = row.Name
		}
	}
	return res.Rows, uids, nil
}

// checkUser guards a write to the user with UUID id ("" for a create) that
// will carry the name planned ("" when the write keeps no name, i.e. delete
// and import). It returns errGone when id does not exist.
func (g *guard) checkUser(ctx context.Context, id, planned string) error {
	if g.protected[planned] {
		return refuse("user %q is in protected_users", planned)
	}
	if id == "" {
		return nil
	}
	rows, protectedUIDs, err := g.users(ctx)
	if err != nil {
		return err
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
	_, protectedUIDs, err := g.users(ctx)
	if err != nil {
		return err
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
