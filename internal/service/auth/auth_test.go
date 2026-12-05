package auth

import (
	"context"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	uRoot   = "00000000-0000-4000-8000-0000000000a0" // root: scope system, uid 0
	uSys    = "00000000-0000-4000-8000-0000000000a1" // scope system
	uIaC    = "00000000-0000-4000-8000-0000000000a2" // protected
	uTwin   = "00000000-0000-4000-8000-0000000000a3" // shares the protected uid
	uAlice  = "00000000-0000-4000-8000-0000000000a4" // ordinary
	gAdmins = "00000000-0000-4000-8000-0000000000b0" // admins, scope system
	gWheel  = "00000000-0000-4000-8000-0000000000b1" // scope system
	gOps    = "00000000-0000-4000-8000-0000000000b2" // protected user is a member
	gStaff  = "00000000-0000-4000-8000-0000000000b3" // ordinary, alice is a member
	gAdmUsr = "00000000-0000-4000-8000-0000000000b4" // named admins, scope user
	gTeam   = "00000000-0000-4000-8000-0000000000b5" // ordinary, empty
	missing = "00000000-0000-4000-8000-0000000000ff"
)

// seeded returns a fake firewall with system objects, the protected user
// homelab-infra-deploy and ordinary objects, and a provider client whose
// protected_users lists homelab-infra-deploy.
func seeded(t *testing.T) (*fakeCore, opnsense.Client) {
	t.Helper()
	f, c, client := newFake(t)
	f.nextID = 100
	f.users = map[string]map[string]string{
		uRoot:  {"name": "root", "uid": "0", "scope": "system"},
		uSys:   {"name": "daemon-x", "uid": "5", "scope": "system"},
		uIaC:   {"name": "homelab-infra-deploy", "uid": "2001", "scope": "user"},
		uTwin:  {"name": "twin", "uid": "2001", "scope": "user"},
		uAlice: {"name": "alice", "uid": "2002", "scope": "user", "disabled": "0", "descr": "Alice", "email": "", "comment": "", "expires": ""},
	}
	f.groups = map[string]map[string]string{
		gAdmins: {"name": "admins", "gid": "1999", "scope": "system", "member": "0,2001"},
		gWheel:  {"name": "wheel", "gid": "0", "scope": "system", "member": ""},
		gOps:    {"name": "ops", "gid": "2010", "scope": "user", "member": "2001", "description": "", "priv": "page-all", "source_networks": ""},
		gStaff:  {"name": "staff", "gid": "2011", "scope": "user", "member": "2002", "description": "", "priv": "", "source_networks": ""},
		gAdmUsr: {"name": "admins", "gid": "2012", "scope": "user", "member": ""},
		gTeam:   {"name": "team", "gid": "2013", "scope": "user", "member": "", "description": "", "priv": "", "source_networks": ""},
	}
	SetProtectedUsers(c, []string{"homelab-infra-deploy"})
	return f, client
}

func newUser(t *testing.T, client opnsense.Client) *userResource {
	r := newUserResource().(*userResource)
	r.client = client
	r.api = apiOf(t, client)
	return r
}

func newGroup(t *testing.T, client opnsense.Client) *groupResource {
	r := newGroupResource().(*groupResource)
	r.client = client
	r.api = apiOf(t, client)
	return r
}

func apiOf(t *testing.T, client opnsense.Client) *api.Client {
	t.Helper()
	return client.Auth().Api
}

func set(vals ...string) types.Set {
	if len(vals) == 0 {
		return emptySet()
	}
	return setOf(vals)
}

func userModel() userResourceModel {
	return userResourceModel{
		Name: types.StringValue("bob"), Disabled: types.BoolValue(true), FullName: types.StringValue("Bob B"),
		Email: types.StringValue("bob@example.org"), Comment: types.StringValue("exporter"), Expires: types.StringValue("01/31/2027"),
		GroupMemberships: set("2011", "2013"), Password: types.StringValue("s3cret"), Id: types.StringUnknown(),
	}
}

func userMinimal() userResourceModel {
	return userResourceModel{
		Name: types.StringValue("bob"), Disabled: types.BoolValue(false), FullName: types.StringValue(""),
		Email: types.StringValue(""), Comment: types.StringValue(""), Expires: types.StringValue(""),
		GroupMemberships: types.SetNull(types.StringType), Password: types.StringNull(), Id: types.StringUnknown(),
	}
}

func groupModel() groupResourceModel {
	return groupResourceModel{
		Name: types.StringValue("exporters"), Description: types.StringValue("metrics"),
		Privileges: set("page-diagnostics-authentication", "page-status-dashboard"), SourceNetworks: set("10.0.0.0/8", "fd00::/8"),
		Gid: types.StringUnknown(), Id: types.StringUnknown(),
	}
}

// Terraform plumbing.

func runCreate[M any](t *testing.T, r resource.Resource, s schema.Schema, model *M) *resource.CreateResponse {
	t.Helper()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(context.Background(), model).HasError())
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	return resp
}

func runUpdate[M any](t *testing.T, r resource.Resource, s schema.Schema, prior, planned *M) *resource.UpdateResponse {
	t.Helper()
	plan, state := tfsdk.Plan{Schema: s}, tfsdk.State{Schema: s}
	require.False(t, plan.Set(context.Background(), planned).HasError())
	require.False(t, state.Set(context.Background(), prior).HasError())
	resp := &resource.UpdateResponse{State: state}
	r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: state}, resp)
	return resp
}

func runRead[M any](t *testing.T, r resource.Resource, s schema.Schema, prior *M) *resource.ReadResponse {
	t.Helper()
	state := tfsdk.State{Schema: s}
	require.False(t, state.Set(context.Background(), prior).HasError())
	resp := &resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, resp)
	return resp
}

func runDelete(t *testing.T, r resource.Resource, s schema.Schema, id string) *resource.DeleteResponse {
	t.Helper()
	state := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}
	require.False(t, state.SetAttribute(context.Background(), path.Root("id"), id).HasError())
	resp := &resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, resp)
	return resp
}

func runImport(t *testing.T, r resource.ResourceWithImportState, s schema.Schema, id string) *resource.ImportStateResponse {
	t.Helper()
	resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
	return resp
}

func stateOf[M any](t *testing.T, st tfsdk.State) M {
	t.Helper()
	var m M
	require.False(t, st.Get(context.Background(), &m).HasError())
	return m
}

// Round trips.

func TestUserModelRoundTrips(t *testing.T) {
	for name, m := range map[string]userResourceModel{
		"all fields":        userModel(),
		"unset optionals":   userMinimal(),
		"no groups managed": func() userResourceModel { m := userMinimal(); m.GroupMemberships = set(); return m }(),
	} {
		m.Id = types.StringValue(uAlice)
		got := convertUserStructToSchema(convertUserSchemaToStruct(&m, m.Password.ValueString()), uAlice, !m.GroupMemberships.IsNull())
		got.Password = m.Password
		assert.Equal(t, &m, got, name)
	}
}

func TestGroupModelRoundTrips(t *testing.T) {
	for name, m := range map[string]groupResourceModel{
		"all fields": groupModel(),
		"empty sets": {Name: types.StringValue("g"), Description: types.StringValue(""), Privileges: set(), SourceNetworks: set()},
	} {
		m.Gid, m.Id = types.StringValue("2020"), types.StringValue(gTeam)
		assert.Equal(t, &m, convertGroupStructToSchema(convertGroupSchemaToStruct(&m), "2020", gTeam), name)
	}
}

// Allowlist.

func TestUserPostsOnlyAllowlistedKeys(t *testing.T) {
	f, client := seeded(t)
	m := userModel()
	resp := runCreate(t, newUser(t, client), userResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, []string{"comment", "descr", "disabled", "email", "expires", "group_memberships", "name", "password"}, keys(f.posts[0].body))
	assert.Equal(t, "2011,2013", f.posts[0].body["group_memberships"])

	m = userMinimal()
	m.Name = types.StringValue("carol")
	resp = runCreate(t, newUser(t, client), userResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, []string{"comment", "descr", "disabled", "email", "expires", "name", "scrambled_password"}, keys(f.posts[1].body),
		"no password and no memberships are posted when unset; core needs a random password instead")
	assert.Equal(t, "1", f.posts[1].body["scrambled_password"])
	assert.NotContains(t, f.posts[0].body, "scrambled_password", "a create with a password does not scramble it")
}

func TestGroupPostsOnlyAllowlistedKeys(t *testing.T) {
	f, client := seeded(t)
	m := groupModel()
	resp := runCreate(t, newGroup(t, client), groupResourceSchema(), &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, []string{"description", "name", "priv", "source_networks"}, keys(f.posts[0].body), "member is never posted")
	got := stateOf[groupResourceModel](t, resp.State)
	assert.Equal(t, "2101", got.Gid.ValueString(), "gid comes from the server")
	want := groupModel()
	want.Gid, want.Id = got.Gid, got.Id
	assert.Equal(t, want, got)
}

// Password.

func TestPasswordPostedOnlyWhenSetOrChanged(t *testing.T) {
	f, client := seeded(t)
	r, s := newUser(t, client), userResourceSchema()

	m := userMinimal()
	resp := runCreate(t, r, s, &m)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.NotContains(t, f.posts[0].body, "password", "create without a password")
	prior := stateOf[userResourceModel](t, resp.State)
	assert.True(t, prior.Password.IsNull())

	steps := []struct {
		name     string
		password types.String
		posted   any // nil: not posted
	}{
		{"null stays unposted", types.StringNull(), nil},
		{"set posts it", types.StringValue("first"), "first"},
		{"unchanged is not posted", types.StringValue("first"), nil},
		{"changed posts it", types.StringValue("second"), "second"},
		{"removed is not posted", types.StringNull(), nil},
	}
	for _, st := range steps {
		planned := prior
		planned.Comment = types.StringValue(st.name) // force a write
		planned.Password = st.password
		uresp := runUpdate(t, r, s, &prior, &planned)
		require.False(t, uresp.Diagnostics.HasError(), "%s: %v", st.name, uresp.Diagnostics)
		body := f.posts[len(f.posts)-1].body
		assert.NotContains(t, body, "scrambled_password", "%s: an update never scrambles", st.name)
		if st.posted == nil {
			assert.NotContains(t, body, "password", st.name)
		} else {
			assert.Equal(t, st.posted, body["password"], st.name)
		}
		prior = stateOf[userResourceModel](t, uresp.State)
		assert.Equal(t, st.password, prior.Password, "%s: state keeps the configured value", st.name)
	}
}

// Membership.

func TestMembershipUntouchedUnlessConfigured(t *testing.T) {
	f, client := seeded(t)
	r, s := newUser(t, client), userResourceSchema()

	// alice, imported: memberships unset.
	prior := userMinimal()
	prior.Name, prior.FullName, prior.Id = types.StringValue("alice"), types.StringValue("Alice"), types.StringValue(uAlice)
	rresp := runRead(t, r, s, &prior)
	require.False(t, rresp.Diagnostics.HasError(), "%v", rresp.Diagnostics)
	assert.True(t, stateOf[userResourceModel](t, rresp.State).GroupMemberships.IsNull(), "an unmanaged membership stays null on read")

	planned := prior
	planned.Comment = types.StringValue("changed")
	uresp := runUpdate(t, r, s, &prior, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.NotContains(t, f.posts[0].body, "group_memberships")
	assert.Equal(t, "2002", f.groups[gStaff]["member"], "alice stays in staff")

	// Managed: move alice from staff to team; others stay.
	prior = stateOf[userResourceModel](t, uresp.State)
	planned = prior
	planned.GroupMemberships = set("2013")
	uresp = runUpdate(t, r, s, &prior, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "2013", f.posts[1].body["group_memberships"])
	assert.Equal(t, "", f.groups[gStaff]["member"])
	assert.Equal(t, "2002", f.groups[gTeam]["member"])
	assert.Equal(t, "2001", f.groups[gOps]["member"], "other users' memberships stay")
	assert.Equal(t, set("2013"), stateOf[userResourceModel](t, uresp.State).GroupMemberships)

	// An empty set removes alice from every group.
	prior = stateOf[userResourceModel](t, uresp.State)
	planned = prior
	planned.GroupMemberships = set()
	uresp = runUpdate(t, r, s, &prior, &planned)
	require.False(t, uresp.Diagnostics.HasError(), "%v", uresp.Diagnostics)
	assert.Equal(t, "", f.posts[2].body["group_memberships"])
	assert.Equal(t, "", f.groups[gTeam]["member"])
	assert.Equal(t, set(), stateOf[userResourceModel](t, uresp.State).GroupMemberships)
}

func TestGroupUpdateKeepsMembers(t *testing.T) {
	f, client := seeded(t)
	prior := groupResourceModel{Name: types.StringValue("staff"), Description: types.StringValue(""), Privileges: set(), SourceNetworks: set(),
		Gid: types.StringValue("2011"), Id: types.StringValue(gStaff)}
	planned := prior
	planned.Privileges = set("page-status-dashboard")
	resp := runUpdate(t, newGroup(t, client), groupResourceSchema(), &prior, &planned)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.NotContains(t, f.posts[0].body, "member")
	assert.Equal(t, "2002", f.groups[gStaff]["member"])
}

// Read-back.

func TestReadBackMismatchNamesFieldsOnlyAndKeepsID(t *testing.T) {
	f, client := seeded(t)
	f.noop = true // "saved", nothing stored: the fake creates no record at all

	// Seed the record the add would create so the read-back finds stale values.
	f.users["0a1b2c3d-0000-4000-8000-000000000101"] = map[string]string{"name": "bob", "uid": "2101", "scope": "user", "disabled": "0", "descr": "stale"}
	m := userModel()
	resp := runCreate(t, newUser(t, client), userResourceSchema(), &m)
	require.True(t, resp.Diagnostics.HasError())
	detail := resp.Diagnostics.Errors()[0].Detail()
	assert.Contains(t, detail, "different values for: comment, descr, disabled, email, expires, group_memberships;")
	assert.NotContains(t, detail, "password", "the password reads back empty by design")
	assert.NotContains(t, detail, "stale")
	assert.NotContains(t, detail, "Bob B")
	assert.NotContains(t, detail, "s3cret")
	assert.Equal(t, "0a1b2c3d-0000-4000-8000-000000000101", stateOf[userResourceModel](t, resp.State).Id.ValueString(), "the user stays tracked")

	f.groups["0a1b2c3d-0000-4000-8000-000000000102"] = map[string]string{"name": "exporters", "gid": "2102", "scope": "user", "description": "stale"}
	g := groupModel()
	gresp := runCreate(t, newGroup(t, client), groupResourceSchema(), &g)
	require.True(t, gresp.Diagnostics.HasError())
	assert.Contains(t, gresp.Diagnostics.Errors()[0].Detail(), "different values for: description, priv, source_networks;")
	assert.Equal(t, "0a1b2c3d-0000-4000-8000-000000000102", stateOf[groupResourceModel](t, gresp.State).Id.ValueString())

	// Update.
	prior := groupResourceModel{Name: types.StringValue("staff"), Description: types.StringValue(""), Privileges: set(), SourceNetworks: set(),
		Gid: types.StringValue("2011"), Id: types.StringValue(gStaff)}
	planned := prior
	planned.Description = types.StringValue("new")
	uresp := runUpdate(t, newGroup(t, client), groupResourceSchema(), &prior, &planned)
	require.True(t, uresp.Diagnostics.HasError())
	assert.Contains(t, uresp.Diagnostics.Errors()[0].Detail(), "different values for: description;")
}

func TestReadRemovesMissingObjects(t *testing.T) {
	_, client := seeded(t)
	u := userMinimal()
	u.Id = types.StringValue(missing)
	resp := runRead(t, newUser(t, client), userResourceSchema(), &u)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())

	g := groupModel()
	g.Gid, g.Id = types.StringValue("1"), types.StringValue(missing)
	gresp := runRead(t, newGroup(t, client), groupResourceSchema(), &g)
	require.False(t, gresp.Diagnostics.HasError(), "%v", gresp.Diagnostics)
	assert.True(t, gresp.State.Raw.IsNull())
}

// Import.

func TestImportValidation(t *testing.T) {
	_, client := seeded(t)
	for name, tt := range map[string]struct {
		r    resource.ResourceWithImportState
		s    schema.Schema
		id   string
		want string // "" = imported
	}{
		"user not a uuid":   {newUser(t, client), userResourceSchema(), "alice", "Expected the UUID"},
		"user unknown":      {newUser(t, client), userResourceSchema(), missing, "no user with UUID"},
		"user ok":           {newUser(t, client), userResourceSchema(), uAlice, ""},
		"user protected":    {newUser(t, client), userResourceSchema(), uIaC, "protected_users"},
		"group not a uuid":  {newGroup(t, client), groupResourceSchema(), "staff", "Expected the UUID"},
		"group unknown":     {newGroup(t, client), groupResourceSchema(), missing, "no group with UUID"},
		"group ok":          {newGroup(t, client), groupResourceSchema(), gStaff, ""},
		"group with member": {newGroup(t, client), groupResourceSchema(), gOps, "protected members: homelab-infra-deploy"},
	} {
		resp := runImport(t, tt.r, tt.s, tt.id)
		if tt.want == "" {
			require.False(t, resp.Diagnostics.HasError(), "%s: %v", name, resp.Diagnostics)
			var id types.String
			require.False(t, resp.State.GetAttribute(context.Background(), path.Root("id"), &id).HasError())
			assert.Equal(t, tt.id, id.ValueString(), name)
			continue
		}
		require.True(t, resp.Diagnostics.HasError(), name)
		assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), tt.want, name)
	}
}

// Lockout guard.

func TestUserGuardRefusesEveryWrite(t *testing.T) {
	targets := map[string]struct {
		id, want string
	}{
		"scope system":             {uSys, `user "daemon-x" has scope system`},
		"uid 0":                    {uRoot, `user "root" has scope system`},
		"protected by name":        {uIaC, `user "homelab-infra-deploy" is in protected_users`},
		"shares the protected uid": {uTwin, `user "twin" shares uid 2001 with protected user "homelab-infra-deploy"`},
	}
	for name, tt := range targets {
		t.Run(name, func(t *testing.T) {
			f, client := seeded(t)
			r, s := newUser(t, client), userResourceSchema()
			prior := userMinimal()
			prior.Name, prior.Id = types.StringValue("renamed-in-state"), types.StringValue(tt.id)
			planned := prior
			planned.Comment = types.StringValue("x")

			uresp := runUpdate(t, r, s, &prior, &planned)
			dresp := runDelete(t, r, s, tt.id)
			iresp := runImport(t, r, s, tt.id)
			for op, d := range map[string]interface {
				HasError() bool
			}{"update": uresp.Diagnostics, "delete": dresp.Diagnostics, "import": iresp.Diagnostics} {
				assert.True(t, d.HasError(), op)
			}
			assert.Contains(t, uresp.Diagnostics.Errors()[0].Detail(), tt.want)
			assert.Contains(t, dresp.Diagnostics.Errors()[0].Detail(), tt.want)
			assert.Contains(t, iresp.Diagnostics.Errors()[0].Detail(), tt.want)
			assert.Empty(t, f.writes(), "nothing is written")
		})
	}

	t.Run("uid 0 in scope user", func(t *testing.T) {
		f, client := seeded(t)
		f.users[uRoot]["scope"] = "user"
		resp := runDelete(t, newUser(t, client), userResourceSchema(), uRoot)
		require.True(t, resp.Diagnostics.HasError())
		assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), `user "root" has uid 0`)
		assert.Empty(t, f.writes())
	})

	t.Run("create with a protected name", func(t *testing.T) {
		f, client := seeded(t)
		m := userMinimal()
		m.Name = types.StringValue("homelab-infra-deploy")
		resp := runCreate(t, newUser(t, client), userResourceSchema(), &m)
		require.True(t, resp.Diagnostics.HasError())
		assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "protected_users")
		assert.Empty(t, f.writes())
	})

	t.Run("renamed to a protected name on the firewall", func(t *testing.T) {
		f, client := seeded(t)
		f.users[uAlice]["name"] = "homelab-infra-deploy"
		delete(f.users, uIaC)
		prior := userMinimal()
		prior.Name, prior.Id = types.StringValue("alice"), types.StringValue(uAlice)
		planned := prior
		planned.Comment = types.StringValue("x")
		resp := runUpdate(t, newUser(t, client), userResourceSchema(), &prior, &planned)
		require.True(t, resp.Diagnostics.HasError())
		assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), `user "homelab-infra-deploy" is in protected_users`)
		assert.Empty(t, f.writes())
	})

	t.Run("ordinary user passes", func(t *testing.T) {
		f, client := seeded(t)
		resp := runDelete(t, newUser(t, client), userResourceSchema(), uAlice)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, []string{"/api/auth/user/del/" + uAlice}, f.writes())
	})
}

func TestGroupGuardRefusesEveryWrite(t *testing.T) {
	targets := map[string]struct {
		id, want string
	}{
		"admins, scope system":   {gAdmins, `group "admins" has scope system`},
		"scope system":           {gWheel, `group "wheel" has scope system`},
		"named admins":           {gAdmUsr, `group "admins" is the administrators group`},
		"has a protected member": {gOps, `group "ops" has protected members: homelab-infra-deploy`},
	}
	for name, tt := range targets {
		t.Run(name, func(t *testing.T) {
			f, client := seeded(t)
			r, s := newGroup(t, client), groupResourceSchema()
			prior := groupResourceModel{Name: types.StringValue("renamed-in-state"), Description: types.StringValue(""), Privileges: set(), SourceNetworks: set(),
				Gid: types.StringValue("1"), Id: types.StringValue(tt.id)}
			planned := prior
			planned.SourceNetworks = set("192.0.2.0/24") // a narrowing

			uresp := runUpdate(t, r, s, &prior, &planned)
			dresp := runDelete(t, r, s, tt.id)
			iresp := runImport(t, r, s, tt.id)
			for _, d := range []string{uresp.Diagnostics.Errors()[0].Detail(), dresp.Diagnostics.Errors()[0].Detail(), iresp.Diagnostics.Errors()[0].Detail()} {
				assert.Contains(t, d, tt.want)
			}
			assert.Empty(t, f.writes(), "nothing is written")
		})
	}

	t.Run("create named admins", func(t *testing.T) {
		f, client := seeded(t)
		m := groupModel()
		m.Name = types.StringValue("admins")
		resp := runCreate(t, newGroup(t, client), groupResourceSchema(), &m)
		require.True(t, resp.Diagnostics.HasError())
		assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "administrators group")
		assert.Empty(t, f.writes())
	})

	t.Run("protected user added on the firewall", func(t *testing.T) {
		f, client := seeded(t)
		f.groups[gStaff]["member"] = "2002,2001"
		resp := runDelete(t, newGroup(t, client), groupResourceSchema(), gStaff)
		require.True(t, resp.Diagnostics.HasError())
		assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "protected members: homelab-infra-deploy")
		assert.Empty(t, f.writes())
	})

	t.Run("ordinary group passes", func(t *testing.T) {
		f, client := seeded(t)
		resp := runDelete(t, newGroup(t, client), groupResourceSchema(), gStaff)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, []string{"/api/auth/group/del/" + gStaff}, f.writes())
	})
}

func TestWritesRefusedWithoutProtectedUsers(t *testing.T) {
	f, _, client := newFake(t) // no SetProtectedUsers for this client
	f.users[uAlice] = map[string]string{"name": "alice", "uid": "2002", "scope": "user"}
	f.groups[gTeam] = map[string]string{"name": "team", "gid": "2013", "scope": "user"}
	u, g := newUser(t, client), newGroup(t, client)

	um := userMinimal()
	gm := groupModel()
	uprior := userMinimal()
	uprior.Name, uprior.Id = types.StringValue("alice"), types.StringValue(uAlice)
	uplanned := uprior
	uplanned.Comment = types.StringValue("x")
	gprior := groupResourceModel{Name: types.StringValue("team"), Description: types.StringValue(""), Privileges: set(), SourceNetworks: set(),
		Gid: types.StringValue("2013"), Id: types.StringValue(gTeam)}
	gplanned := gprior
	gplanned.Description = types.StringValue("x")
	diags := []interface {
		HasError() bool
	}{
		runCreate(t, u, userResourceSchema(), &um).Diagnostics,
		runCreate(t, g, groupResourceSchema(), &gm).Diagnostics,
		runUpdate(t, u, userResourceSchema(), &uprior, &uplanned).Diagnostics,
		runUpdate(t, g, groupResourceSchema(), &gprior, &gplanned).Diagnostics,
		runDelete(t, u, userResourceSchema(), uAlice).Diagnostics,
		runDelete(t, g, groupResourceSchema(), gTeam).Diagnostics,
		runImport(t, u, userResourceSchema(), uAlice).Diagnostics,
		runImport(t, g, groupResourceSchema(), gTeam).Diagnostics,
	}
	for i, d := range diags {
		assert.True(t, d.HasError(), "operation %d", i)
	}
	assert.Empty(t, f.writes())
}

func TestUnresolvableProtectedNameRefusesEveryWrite(t *testing.T) {
	for name, protected := range map[string][]string{
		"name with no live user":     {"homelab-infra-deploy", "ghost"},
		"name of a user without uid": {"homelab-infra-deploy", "nouid"},
	} {
		t.Run(name, func(t *testing.T) {
			f, client := seeded(t)
			f.users["00000000-0000-4000-8000-0000000000a9"] = map[string]string{"name": "nouid", "uid": "", "scope": "user"}
			SetProtectedUsers(apiOf(t, client), protected)
			u, g := newUser(t, client), newGroup(t, client)
			um, gm := userMinimal(), groupModel()
			uprior := userMinimal()
			uprior.Name, uprior.Id = types.StringValue("alice"), types.StringValue(uAlice)
			uplanned := uprior
			uplanned.Comment = types.StringValue("x")
			for op, d := range map[string]interface {
				HasError() bool
				Errors() diag.Diagnostics
			}{
				"create user":  runCreate(t, u, userResourceSchema(), &um).Diagnostics,
				"create group": runCreate(t, g, groupResourceSchema(), &gm).Diagnostics,
				"update user":  runUpdate(t, u, userResourceSchema(), &uprior, &uplanned).Diagnostics,
				"delete user":  runDelete(t, u, userResourceSchema(), uAlice).Diagnostics,
				"delete group": runDelete(t, g, groupResourceSchema(), gTeam).Diagnostics,
				"import user":  runImport(t, u, userResourceSchema(), uAlice).Diagnostics,
				"import group": runImport(t, g, groupResourceSchema(), gTeam).Diagnostics,
			} {
				require.True(t, d.HasError(), op)
				assert.Contains(t, d.Errors()[0].Detail(), "must each name exactly one live user", op)
			}
			assert.Empty(t, f.writes())
		})
	}
}

func TestSystemGroupMembershipRefused(t *testing.T) {
	for name, tt := range map[string]struct{ gid, want string }{
		"admins by gid":            {"1999", "gid 1999 (admins)"},
		"scope system, live":       {"0", "gid 0 (wheel, scope system)"},
		"named admins, scope user": {"2012", "gid 2012 (admins, scope user)"},
	} {
		t.Run(name, func(t *testing.T) {
			f, client := seeded(t)
			r, s := newUser(t, client), userResourceSchema()
			m := userMinimal()
			m.GroupMemberships = set("2011", tt.gid)
			resp := runCreate(t, r, s, &m)
			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), tt.want)

			prior := userMinimal()
			prior.Name, prior.Id = types.StringValue("alice"), types.StringValue(uAlice)
			planned := prior
			planned.GroupMemberships = set(tt.gid)
			uresp := runUpdate(t, r, s, &prior, &planned)
			require.True(t, uresp.Diagnostics.HasError())
			assert.Contains(t, uresp.Diagnostics.Errors()[0].Detail(), tt.want)
			assert.Empty(t, f.writes())

			presp := runModifyPlan(t, r, s, &m)
			require.True(t, presp.Diagnostics.HasError(), "refused at plan time")
			assert.Contains(t, presp.Diagnostics.Errors()[0].Detail(), tt.want)
		})
	}
}

func TestModifyPlanRefusesProtectedName(t *testing.T) {
	f, client := seeded(t)
	r, s := newUser(t, client), userResourceSchema()
	m := userMinimal()
	m.Name = types.StringValue("homelab-infra-deploy")
	resp := runModifyPlan(t, r, s, &m)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), `user "homelab-infra-deploy" is in protected_users`)

	ok := userMinimal()
	ok.GroupMemberships = set("2011")
	require.False(t, runModifyPlan(t, r, s, &ok).Diagnostics.HasError())
	unknown := userMinimal()
	unknown.Name = types.StringUnknown()
	unknown.GroupMemberships = types.SetUnknown(types.StringType)
	require.False(t, runModifyPlan(t, r, s, &unknown).Diagnostics.HasError(), "unknown values are left to the live guard")
	assert.Empty(t, f.writes())
}

func runModifyPlan[M any](t *testing.T, r resource.ResourceWithModifyPlan, s schema.Schema, planned *M) *resource.ModifyPlanResponse {
	t.Helper()
	plan := tfsdk.Plan{Schema: s}
	require.False(t, plan.Set(context.Background(), planned).HasError())
	resp := &resource.ModifyPlanResponse{Plan: plan}
	r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{Plan: plan, State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}}, resp)
	return resp
}

func TestProtectedUsersArePerClient(t *testing.T) {
	_, a, _ := newFake(t)
	_, b, _ := newFake(t)
	SetProtectedUsers(a, []string{"one"})
	SetProtectedUsers(b, nil)
	pa, err := protectedFor(a)
	require.NoError(t, err)
	pb, err := protectedFor(b)
	require.NoError(t, err)
	assert.True(t, pa["one"])
	assert.Empty(t, pb, "an empty list is configured, not missing")
}

func TestDeleteOfMissingObjectSucceedsWithoutWrite(t *testing.T) {
	f, client := seeded(t)
	require.False(t, runDelete(t, newUser(t, client), userResourceSchema(), missing).Diagnostics.HasError())
	require.False(t, runDelete(t, newGroup(t, client), groupResourceSchema(), missing).Diagnostics.HasError())
	assert.Empty(t, f.writes())
}

// Schema.

func TestSchemaShape(t *testing.T) {
	ctx := context.Background()
	us, gs := userResourceSchema(), groupResourceSchema()
	require.False(t, us.ValidateImplementation(ctx).HasError())
	require.False(t, gs.ValidateImplementation(ctx).HasError())

	pw := us.Attributes["password"].(schema.StringAttribute)
	assert.True(t, pw.Sensitive && pw.Optional && !pw.Computed)
	gm := us.Attributes["group_memberships"].(schema.SetAttribute)
	assert.True(t, gm.Optional && !gm.Computed, "unset memberships stay null and unmanaged")
	gid := gs.Attributes["gid"].(schema.StringAttribute)
	assert.True(t, gid.Computed && !gid.Optional)
	for _, s := range []schema.Schema{us, gs} {
		assert.NotContains(t, s.Attributes, "member")
		assert.NotContains(t, s.Attributes, "scope")
		assert.NotContains(t, s.Attributes, "shell")
	}

	expires := us.Attributes["expires"].(schema.StringAttribute)
	for v, bad := range map[string]bool{"": false, "01/31/2027": false, "2027-01-31": true, "1/31/2027": true, "+1 day": true} {
		assert.Equal(t, bad, failsString(ctx, expires.Validators, v), v)
	}
	gname := gs.Attributes["name"].(schema.StringAttribute)
	assert.True(t, failsString(ctx, gname.Validators, "has space"))
	assert.False(t, failsString(ctx, gname.Validators, "iac_canary"))

	gmv := gm.Validators
	for v, bad := range map[string]bool{"2011": false, "staff": true} {
		resp := &validator.SetResponse{}
		for _, val := range gmv {
			val.ValidateSet(ctx, validator.SetRequest{Path: path.Root("x"), ConfigValue: set(v)}, resp)
		}
		assert.Equal(t, bad, resp.Diagnostics.HasError(), v)
	}
}

func failsString(ctx context.Context, vs []validator.String, v string) bool {
	resp := &validator.StringResponse{}
	for _, val := range vs {
		val.ValidateString(ctx, validator.StringRequest{Path: path.Root("x"), ConfigValue: types.StringValue(v)}, resp)
	}
	return resp.Diagnostics.HasError()
}
