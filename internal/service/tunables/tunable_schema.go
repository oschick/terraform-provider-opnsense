package tunables

import (
	"regexp"

	"github.com/browningluke/opnsense-go/pkg/tunables"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// tunableResourceModel describes the resource data model.
type tunableResourceModel struct {
	Tunable     types.String `tfsdk:"tunable"`
	Value       types.String `tfsdk:"value"`
	Description types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

func tunableResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "System tunables (`System: Settings: Tunables`): sysctl OIDs and boot-time loader tunables. " +
			"Import takes the UUID of a stored tunable. Built-in default entries that have no stored item are listed under the key `md5(tunable)` (32 hex characters), which is not a UUID and can't be imported.\n\n" +
			"~> **When values apply.** Every write runs core's tunables reconfigure, which applies each OID to the running system and rewrites the loader configuration. " +
			"Boot-time (loader) tunables are only read at boot, so changing one has no live effect until the next reboot.\n\n" +
			"~> **Delete semantics.** On the reconfigure that follows a delete, a removed key returns to its built-in default if it has one. " +
			"Any other removed key keeps its live value until the next reboot.\n\n" +
			"~> **Empty value.** `value = \"\"` is allowed. It means the default only for a key that has a built-in default; for any other key core drops it: no live change and no `loader.conf` line.\n\n" +
			"~> **One item per key.** Core has no uniqueness rule and the later item wins live. Creating a tunable fails when a stored item with the same name already exists; the error gives its UUID to import.",
		Attributes: map[string]schema.Attribute{
			"tunable": schema.StringAttribute{
				MarkdownDescription: "Name of the tunable, e.g. `net.inet.ip.forwarding`: letters, digits and `_ . % -` only, because it is written to `loader.conf`. Changing it replaces the tunable.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringvalidator.RegexMatches(regexp.MustCompile(`^[A-Za-z0-9_.%-]+$`),
						"must consist of letters, digits and `_ . % -`"),
				},
			},
			"value": schema.StringAttribute{
				MarkdownDescription: "Value of the tunable. `\"\"` means the default. A `\"` character or a line break is rejected, because the value is written to `loader.conf` as `key=\"value\"`, and so is the literal `default`, which core rewrites to an empty value (use `\"\"`). A `$` in a value may be expanded by the boot loader, so the boot-time value can differ from the live one.",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description for your reference. Unset keeps the live value; core fills an empty description from the sysctl description, so an explicit `\"\"` is rejected.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the tunable.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func convertTunableSchemaToStruct(d *tunableResourceModel) *tunables.Tunable {
	return &tunables.Tunable{
		Tunable:     d.Tunable.ValueString(),
		Value:       d.Value.ValueString(),
		Description: d.Description.ValueString(),
	}
}

func convertTunableStructToSchema(d *tunables.Tunable) *tunableResourceModel {
	return &tunableResourceModel{
		Tunable:     types.StringValue(d.Tunable),
		Value:       types.StringValue(d.Value),
		Description: types.StringValue(d.Description),
	}
}
