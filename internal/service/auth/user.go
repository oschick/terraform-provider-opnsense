package auth

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/auth"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &userResource{}
var _ resource.ResourceWithConfigure = &userResource{}
var _ resource.ResourceWithImportState = &userResource{}
var _ resource.ResourceWithModifyPlan = &userResource{}

type userResource struct {
	base
}

func newUserResource() resource.Resource {
	return &userResource{}
}

type userResourceModel struct {
	Name             types.String `tfsdk:"name"`
	Disabled         types.Bool   `tfsdk:"disabled"`
	FullName         types.String `tfsdk:"full_name"`
	Email            types.String `tfsdk:"email"`
	Comment          types.String `tfsdk:"comment"`
	Expires          types.String `tfsdk:"expires"`
	GroupMemberships types.Set    `tfsdk:"group_memberships"`
	Password         types.String `tfsdk:"password"`

	Id types.String `tfsdk:"id"`
}

func (r *userResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_auth_user"
}

func (r *userResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = userResourceSchema()
}

func optString(description string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description + " Defaults to `\"\"`.",
		Optional:            true,
		Computed:            true,
		Default:             stringdefault.StaticString(""),
	}
}

func userResourceSchema() schema.Schema {
	expires := optString("Expiry date as `MM/DD/YYYY`; the account is disabled after it.")
	expires.Validators = []validator.String{stringvalidator.RegexMatches(
		regexp.MustCompile(`^$|^(0[1-9]|1[0-2])/(0[1-9]|[12][0-9]|3[01])/[0-9]{4}$`), "must be MM/DD/YYYY",
	)}

	return schema.Schema{
		MarkdownDescription: "Local users of OPNsense (System: Access: Users). Import takes the UUID of the user.\n\n" +
			"~> **Root-of-trust use only.** Use this resource only in a configuration applied by the operator whose state automation cannot read.\n\n" +
			"~> **Lockout guard.** Before every create, update, delete and import the provider reads the firewall and refuses the user when it has scope `system` or uid 0, " +
			"is listed in the provider's `protected_users`, or shares a uid with a protected user, and refuses memberships in system groups such as `admins`. A protected name or a known system-group membership is also refused at plan time. " +
			"The provider refuses every write while `protected_users` is not set or any of its names does not match exactly one live user.\n\n" +
			"~> **Import, then write every live value.** Unset attributes take their default, so applying a partial configuration after an import resets `disabled`, `full_name`, `email`, `comment` and `expires`. " +
			"Copy the live values into the configuration before the first apply.\n\n" +
			"~> **Only the attributes here are written.** The provider never posts the user's own privileges, API keys, OTP seed, SSH keys, shell, landing page, language or dashboard, so OPNsense keeps them as they are. The shell is left out on purpose: it decides console and SSH access.\n\n" +
			"~> **Password.** OPNsense never returns the password. The provider keeps the configured value in state and never reads it back, so a password changed on the firewall is invisible to a plan. " +
			"Create sends it when set; an update sends it only when its configured value changed. Removing `password` from the configuration does not clear it on the firewall. A user created without a password gets a random one from OPNsense, so it cannot log in with a password. An imported account has no `password` in state: setting `password` on it, such as a human admin account, replaces the live password on the first apply.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the user back and fails when OPNsense returned different values. Only the field names are reported.",
		Version: 1,
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "User name. Changing it replaces the user.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"disabled": schema.BoolAttribute{
				MarkdownDescription: "When enabled, the user cannot log in. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"full_name": optString("Full name of the user."),
			"email":     optString("E-mail address of the user."),
			"comment":   optString("Comment for your reference."),
			"expires":   expires,
			"group_memberships": schema.SetAttribute{
				MarkdownDescription: "Group IDs (`opnsense_auth_group.<name>.gid`) the user belongs to. Unset leaves the user's memberships as they are and the provider never posts them; " +
					"an empty set removes the user from every group. Changing it adds or removes only this user. System groups such as `admins` (gid 1999) are refused: admin membership stays manual.",
				ElementType: types.StringType,
				Optional:    true,
				Validators: []validator.Set{setvalidator.ValueStringsAre(
					stringvalidator.RegexMatches(regexp.MustCompile(`^[0-9]+$`), "must be a numeric group ID"),
				)},
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "Password. Sensitive and stored in state; see the note on this resource: it is never read back, and removing it does not clear it.",
				Optional:            true,
				Sensitive:           true,
			},
			"id": idAttr("user"),
		},
	}
}

// convertUserSchemaToStruct builds the write payload. An empty password is not
// posted, and unset group_memberships are not posted.
func convertUserSchemaToStruct(d *userResourceModel, password string) *auth.User {
	u := &auth.User{
		Name:     d.Name.ValueString(),
		Disabled: tools.BoolToString(d.Disabled.ValueBool()),
		Fullname: d.FullName.ValueString(),
		Email:    d.Email.ValueString(),
		Comment:  d.Comment.ValueString(),
		Expires:  d.Expires.ValueString(),
		Password: password,
	}
	if !d.GroupMemberships.IsNull() && !d.GroupMemberships.IsUnknown() {
		gids := api.SelectedMapList(tools.SetToStringSlice(d.GroupMemberships))
		if gids == nil {
			gids = api.SelectedMapList{}
		}
		u.GroupMemberships = &gids
	}
	return u
}

// convertUserStructToSchema leaves Password null; callers set it, because core
// never returns it. Memberships are mapped only when managed.
func convertUserStructToSchema(d *auth.User, id string, memberships bool) *userResourceModel {
	m := &userResourceModel{
		Name:             types.StringValue(d.Name),
		Disabled:         types.BoolValue(tools.StringToBool(d.Disabled)),
		FullName:         types.StringValue(d.Fullname),
		Email:            types.StringValue(d.Email),
		Comment:          types.StringValue(d.Comment),
		Expires:          types.StringValue(d.Expires),
		GroupMemberships: types.SetNull(types.StringType),
		Password:         types.StringNull(),
		Id:               types.StringValue(id),
	}
	if memberships {
		var gids []string
		if d.GroupMemberships != nil {
			gids = *d.GroupMemberships
		}
		m.GroupMemberships = setOf(gids)
	}
	return m
}

// plannedGIDs returns the group IDs a write posts: nil when memberships are unmanaged or unknown.
func plannedGIDs(d *userResourceModel) []string {
	if d.GroupMemberships.IsNull() || d.GroupMemberships.IsUnknown() {
		return nil
	}
	return tools.SetToStringSlice(d.GroupMemberships)
}

// ModifyPlan refuses at plan time what the live guard would refuse at apply:
// a protected name, and a known membership in a system-scope group.
func (r *userResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return // destroy, or the provider is not configured yet
	}
	var data userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := r.guard()
	if err != nil {
		resp.Diagnostics.AddError("Lockout guard", err.Error())
		return
	}
	if !data.Name.IsUnknown() && g.protected[data.Name.ValueString()] {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Lockout guard",
			refuse("user %q is in protected_users", data.Name.ValueString()).Error())
	}
	if err := g.checkMemberships(ctx, plannedGIDs(&data)); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("group_memberships"), "Lockout guard", err.Error())
	}
}

// passwordToSend returns the password for an update: the planned value when it
// differs from the prior state, otherwise "" so core keeps the stored one.
func passwordToSend(plan, prior types.String) string {
	if plan.Equal(prior) {
		return ""
	}
	return plan.ValueString()
}

func (r *userResource) readBack(ctx context.Context, id string, sent *auth.User, memberships bool, password types.String) (*userResourceModel, error) {
	live, err := r.client.Auth().GetUser(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertUserStructToSchema(live, id, memberships)
	model.Password = password
	if sent != nil {
		// The password reads back empty by design; scrambled_password is volatile.
		if diff := differingFields(sent, live, "password", "scrambled_password"); len(diff) > 0 {
			return model, fmt.Errorf("OPNsense saved the user but returned different values for: %s; the write did not take effect", strings.Join(diff, ", "))
		}
	}
	return model, nil
}

func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	g, err := r.guard()
	if err == nil {
		err = g.checkUser(ctx, "", data.Name.ValueString(), plannedGIDs(&data))
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to create user", err.Error())
		return
	}

	managed := !data.GroupMemberships.IsNull()
	sent := convertUserSchemaToStruct(&data, data.Password.ValueString())
	if sent.Password == "" {
		// Core requires a password on add; without one it sets a random one.
		// Only ever on add: on set the flag would randomise the password again.
		sent.ScrambledPassword = "1"
	}
	id, err := r.client.Auth().AddUser(ctx, sent)
	// When the read-back fails, state takes what was sent so the created user stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id, sent, managed, data.Password)
		if state == nil {
			state = convertUserStructToSchema(sent, id, managed)
			state.Password = data.Password
		}
		if err == nil {
			err = readErr
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create user, got error: %s", err))
		return
	}
	tflog.Trace(ctx, "created a user")
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, data.Id.ValueString(), nil, !data.GroupMemberships.IsNull(), data.Password)
	if err != nil {
		var notFound *errs.NotFoundError
		if errors.As(err, &notFound) {
			tflog.Warn(ctx, "user not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read user, got error: %s", err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, prior userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := data.Id.ValueString()

	g, err := r.guard()
	if err == nil {
		err = g.checkUser(ctx, id, data.Name.ValueString(), plannedGIDs(&data))
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to update user", err.Error())
		return
	}

	sent := convertUserSchemaToStruct(&data, passwordToSend(data.Password, prior.Password))
	if err := r.client.Auth().UpdateUser(ctx, id, sent); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update user, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, id, sent, !data.GroupMemberships.IsNull(), data.Password)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to verify user after update, got error: %s", err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}

	g, err := r.guard()
	if err == nil {
		err = g.checkUser(ctx, id.ValueString(), "", nil)
	}
	if errors.Is(err, errGone) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete user", err.Error())
		return
	}

	if err := r.client.Auth().DeleteUser(ctx, id.ValueString()); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete user, got error: %s", err))
	}
}

// ImportState takes the UUID of a user that passes the lockout guard. The
// import leaves group_memberships and password unset, so neither is posted
// until the configuration sets it.
func (r *userResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	g, err := r.guard()
	if err != nil {
		resp.Diagnostics.AddError("Import refused", err.Error())
		return
	}
	importChecked(ctx, "user", req, resp, func(id string) error { return g.checkUser(ctx, id, "", nil) })
}
