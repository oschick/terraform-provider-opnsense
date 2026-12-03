package firewall

import (
	"regexp"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/firewall"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// interfaceGroupResourceModel describes the resource data model.
type interfaceGroupResourceModel struct {
	Name        types.String `tfsdk:"name"`
	Members     types.Set    `tfsdk:"members"`
	NoGroup     types.Bool   `tfsdk:"nogroup"`
	Sequence    types.Int64  `tfsdk:"sequence"`
	Description types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

func interfaceGroupResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Firewall interface groups. Only user-defined groups are managed: the built-ins `openvpn`, `enc0` and `wireguard` have no UUID and can't be imported. " +
			"Core renames a group in place and rewrites the rules that use it, so a rename is an in-place update. Rules managed here must switch to the new name in the same change. A group that a rule uses can't be deleted, which also rules out a replace.\n\n" +
			"~> **Interface options.** A stored member that is no longer an option (a disabled or removed interface) reads back missing, which gives a diff that can't be applied; fix the member first.\n\n" +
			"~> **Interface assignment.** `members` takes logical interface identifiers, e.g. `wan` or `opt3`. To look them up by description, " +
			"filter the `opnsense_interfaces_overview_all` data source: " +
			"`[for i in data.opnsense_interfaces_overview_all.all.interfaces : i.identifier if contains([\"IOT\", \"GUEST\"], i.description)]`.\n\n" +
			"Known limitation: when OPNsense saves a change but the service reconfigure then fails, the apply reports the error and the next plan shows no change, so the reconfigure is not retried; run it from the OPNsense GUI or change the object again.",

		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Group name: letters, digits and underscores, at most 15 characters, not starting or ending with a digit, and not the name of an existing interface (core checks that last rule). Changing it renames the group in place.",
				Required:            true,
			},
			"members": schema.SetAttribute{
				ElementType:         types.StringType,
				MarkdownDescription: "Logical identifiers of the member interfaces. At least one. See the note on interface assignment.",
				Required:            true,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
				},
			},
			"nogroup": schema.BoolAttribute{
				MarkdownDescription: "Do not show the group in the interface menus (core's \"(no) GUI groups\" option). Unset keeps the live value; a new group gets `false`.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"sequence": schema.Int64Attribute{
				MarkdownDescription: "Sort order, 0 to 9999. Unset keeps the live value; a new group gets `0`, which is core's default.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description for your reference. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the group.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

var (
	groupNameCharset = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
	groupNameDigit   = regexp.MustCompile(`^[0-9]|[0-9]$`)
)

// groupNameProblems lists the core rules a known group name breaks
// (GroupNameField.php). Null and unknown names are not judged.
func groupNameProblems(name types.String) []string {
	if name.IsNull() || name.IsUnknown() {
		return nil
	}
	n := name.ValueString()
	var problems []string
	if !groupNameCharset.MatchString(n) {
		problems = append(problems, "Only letters, digits and underscores are allowed, and the name must not be empty.")
	}
	if len(n) > 15 {
		problems = append(problems, "The name must not be longer than 15 characters.")
	}
	if groupNameDigit.MatchString(n) {
		problems = append(problems, "The name must not start or end with a digit.")
	}
	return problems
}

func convertInterfaceGroupSchemaToStruct(d *interfaceGroupResourceModel) *firewall.Group {
	return &firewall.Group{
		Name:        d.Name.ValueString(),
		Members:     api.SelectedMapList(tools.SetToStringSlice(d.Members)),
		NoGroup:     tools.BoolToString(d.NoGroup.ValueBool()),
		Sequence:    tools.Int64ToString(d.Sequence.ValueInt64()),
		Description: d.Description.ValueString(),
	}
}

func convertInterfaceGroupStructToSchema(d *firewall.Group) *interfaceGroupResourceModel {
	return &interfaceGroupResourceModel{
		Name:        types.StringValue(d.Name),
		Members:     tools.StringSliceToSet(d.Members),
		NoGroup:     types.BoolValue(tools.StringToBool(d.NoGroup)),
		Sequence:    types.Int64Value(tools.StringToInt64(d.Sequence)),
		Description: types.StringValue(d.Description),
	}
}
