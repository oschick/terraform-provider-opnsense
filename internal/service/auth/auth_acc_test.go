package auth_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	libauth "github.com/browningluke/opnsense-go/pkg/auth"
	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Acceptance tests touch only objects named iac-acc-*; root and system objects are only read.

func accController(t *testing.T) *libauth.Controller {
	t.Helper()
	return &libauth.Controller{Api: api.NewClient(api.Options{
		Uri: os.Getenv("OPNSENSE_URI"), APIKey: os.Getenv("OPNSENSE_API_KEY"), APISecret: os.Getenv("OPNSENSE_API_SECRET"),
		AllowInsecure: true, MaxRetries: 2, MinBackoff: 1, MaxBackoff: 5,
	})}
}

// accNoLeftovers fails when any iac-acc-* user the configuration made is left; groups are checked by the test that made them.
func accNoLeftovers(t *testing.T) resource.TestCheckFunc {
	return func(*terraform.State) error {
		res, err := accController(t).UserSearch(context.Background())
		if err != nil {
			return err
		}
		for _, row := range res.Rows {
			// iac-acc-protected belongs to the test, which deletes it in t.Cleanup.
			if strings.HasPrefix(row.Name, "iac-acc-") && row.Name != "iac-acc-protected" {
				return fmt.Errorf("user %s left behind", row.Name)
			}
		}
		return nil
	}
}

func accGroupGone(t *testing.T, ids ...*string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		for _, id := range ids {
			if _, err := accController(t).GetGroupIdentity(context.Background(), *id); err == nil {
				return fmt.Errorf("group %s left behind", *id)
			}
		}
		return nil
	}
}

const accProvider = `
provider "opnsense" {
  protected_users = ["iac-acc-protected"]
}
`

// accProtectedUser creates the disabled user iac-acc-protected that
// accProvider protects; protected names must resolve to a live user.
func accProtectedUser(t *testing.T, groups ...string) string {
	t.Helper()
	ctx := context.Background()
	c := accController(t)
	member := api.SelectedMapList(groups)
	id, err := c.AddUser(ctx, &libauth.User{Name: "iac-acc-protected", Disabled: "1", ScrambledPassword: "1", GroupMemberships: &member})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DeleteUser(ctx, id) })
	return id
}

func TestAccAuthGroupAndUser(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC to run acceptance tests")
	}
	acctest.AccPreCheck(t)
	accProtectedUser(t)
	var groupID string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             resource.ComposeTestCheckFunc(accNoLeftovers(t), accGroupGone(t, &groupID)),
		Steps: []resource.TestStep{
			{
				Config: accProvider + `
resource "opnsense_auth_group" "g" {
  name            = "iac-acc-group"
  description     = "acceptance"
  privileges      = ["page-diagnostics-authentication"]
  source_networks = ["192.0.2.0/24"]
}

resource "opnsense_auth_user" "u" {
  name              = "iac-acc-user"
  full_name         = "Acceptance User"
  email             = "acc@example.org"
  comment           = "acceptance"
  expires           = "12/31/2030"
  password          = "Acc-pass-1-xyz"
  group_memberships = [opnsense_auth_group.g.gid]
}

resource "opnsense_auth_user" "nopw" {
  name     = "iac-acc-nopw"
  disabled = true
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_auth_user.nopw", "name", "iac-acc-nopw"),
					resource.TestCheckResourceAttrSet("opnsense_auth_group.g", "gid"),
					resource.TestCheckResourceAttr("opnsense_auth_group.g", "privileges.#", "1"),
					resource.TestCheckResourceAttr("opnsense_auth_group.g", "source_networks.0", "192.0.2.0/24"),
					resource.TestCheckResourceAttr("opnsense_auth_user.u", "disabled", "false"),
					resource.TestCheckResourceAttr("opnsense_auth_user.u", "expires", "12/31/2030"),
					resource.TestCheckResourceAttrPair("opnsense_auth_user.u", "group_memberships.0", "opnsense_auth_group.g", "gid"),
					func(s *terraform.State) error {
						groupID = s.RootModule().Resources["opnsense_auth_group.g"].Primary.ID
						return nil
					},
				),
			},
			{ResourceName: "opnsense_auth_group.g", ImportState: true, ImportStateVerify: true},
			{
				ResourceName: "opnsense_auth_user.u", ImportState: true, ImportStateVerify: true,
				// The import leaves both unmanaged: the password is never read, memberships stay null.
				ImportStateVerifyIgnore: []string{"password", "group_memberships"},
			},
			{
				Config: accProvider + `
resource "opnsense_auth_group" "g" {
  name        = "iac-acc-group"
  description = "acceptance updated"
  privileges  = ["page-diagnostics-authentication", "page-status-trafficgraph"]
}

resource "opnsense_auth_user" "u" {
  name              = "iac-acc-user"
  disabled          = true
  comment           = "updated"
  password          = "Acc-pass-2-xyz"
  group_memberships = []
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_auth_group.g", "description", "acceptance updated"),
					resource.TestCheckResourceAttr("opnsense_auth_group.g", "privileges.#", "2"),
					resource.TestCheckResourceAttr("opnsense_auth_group.g", "source_networks.#", "0"),
					resource.TestCheckResourceAttr("opnsense_auth_user.u", "disabled", "true"),
					resource.TestCheckResourceAttr("opnsense_auth_user.u", "full_name", ""),
					resource.TestCheckResourceAttr("opnsense_auth_user.u", "expires", ""),
					resource.TestCheckResourceAttr("opnsense_auth_user.u", "group_memberships.#", "0"),
				),
			},
			{
				// Memberships managed again, then dropped from config: the last step must not post them.
				Config: accProvider + `
resource "opnsense_auth_group" "g" {
  name = "iac-acc-group"
}

resource "opnsense_auth_user" "u" {
  name              = "iac-acc-user"
  group_memberships = [opnsense_auth_group.g.gid]
}`,
				Check: resource.TestCheckResourceAttr("opnsense_auth_user.u", "group_memberships.#", "1"),
			},
			{
				Config: accProvider + `
resource "opnsense_auth_group" "g" {
  name = "iac-acc-group"
}

resource "opnsense_auth_user" "u" {
  name    = "iac-acc-user"
  comment = "memberships unmanaged"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("opnsense_auth_user.u", "group_memberships"),
					func(s *terraform.State) error {
						u := s.RootModule().Resources["opnsense_auth_user.u"].Primary.ID
						live, err := accController(t).GetUser(context.Background(), u)
						if err != nil {
							return err
						}
						if live.GroupMemberships == nil || len(*live.GroupMemberships) != 1 {
							return fmt.Errorf("unmanaged memberships changed on the firewall")
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAccAuthGuardRefusesImports imports root, admins, a protected user and a
// group holding that user; every import must be refused.
func TestAccAuthGuardRefusesImports(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC to run acceptance tests")
	}
	acctest.AccPreCheck(t)
	ctx := context.Background()
	c := accController(t)

	gid, err := c.AddGroup(ctx, &libauth.Group{Name: "iac-acc-protgrp"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DeleteGroup(ctx, gid) })
	ident, err := c.GetGroupIdentity(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	uid := accProtectedUser(t, ident.GroupId)

	res, err := c.UserSearch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rootID string
	for _, row := range res.Rows {
		if row.Name == "root" {
			rootID = row.Id
		}
	}
	adminsID := accFindGroup(t, "admins")
	if rootID == "" || adminsID == "" {
		t.Fatal("root or admins not found")
	}

	config := accProvider + `
resource "opnsense_auth_user" "u" {
  name = "iac-acc-import"
}
resource "opnsense_auth_group" "g" {
  name = "iac-acc-import"
}`
	step := func(addr, id, want string) resource.TestStep {
		return resource.TestStep{Config: config, ResourceName: addr, ImportState: true, ImportStateId: id, ExpectError: regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(want), " ", `\s+`))}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			step("opnsense_auth_user.u", rootID, `user "root" has scope system`),
			step("opnsense_auth_group.g", adminsID, `group "admins" has scope system`),
			step("opnsense_auth_user.u", uid, `user "iac-acc-protected" is in protected_users`),
			step("opnsense_auth_group.g", gid, `group "iac-acc-protgrp" has protected members: iac-acc-protected`),
			{
				Config: accProvider + `
resource "opnsense_auth_user" "u" {
  name              = "iac-acc-admin"
  group_memberships = ["1999"]
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`gid 1999 \(admins\)`),
			},
			{
				Config: accProvider + `
resource "opnsense_auth_user" "u" {
  name = "iac-acc-protected"
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`is in protected_users`),
			},
		},
	})
}

// accFindGroup finds a group UUID by name through the group search endpoint.
func accFindGroup(t *testing.T, name string) string {
	t.Helper()
	var out struct {
		Rows []struct {
			UUID string `json:"uuid"`
			Name string `json:"name"`
		} `json:"rows"`
	}
	_, err := api.Call(accController(t).Api, context.Background(), api.RPCOpts{BaseEndpoint: "/auth/group/search", Method: "GET"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Rows {
		if r.Name == name {
			return r.UUID
		}
	}
	return ""
}
