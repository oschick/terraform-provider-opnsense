package settings

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	pathPattern     = regexp.MustCompile(`^[a-z0-9_]+/[a-z0-9_]+$`)
	applyPattern    = regexp.MustCompile(`^[a-z0-9_]+/[a-z0-9_]+/[a-z0-9_]+$`)
	modelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	valueKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`)
)

type settingsResourceModel struct {
	Id       types.String `tfsdk:"id"`
	Path     types.String `tfsdk:"path"`
	ModelKey types.String `tfsdk:"model_key"`
	Values   types.Map    `tfsdk:"values"`
	Apply    types.List   `tfsdk:"apply"`
	Applied  types.Bool   `tfsdk:"applied"`
}

// allowedApplyActions are the service actions an apply endpoint may call.
var allowedApplyActions = map[string]bool{"reconfigure": true, "restart": true, "reload": true}

// validateApply ties an apply endpoint to the settings path: the same module,
// and a service action that applies configuration.
func validateApply(path, endpoint string) error {
	if !applyPattern.MatchString(endpoint) {
		return fmt.Errorf("%q must look like `module/controller/action`", endpoint)
	}
	parts := strings.Split(endpoint, "/")
	if module := strings.Split(path, "/")[0]; parts[0] != module {
		return fmt.Errorf("%q must be in the module of path %q (%s)", endpoint, path, module)
	}
	if !allowedApplyActions[parts[2]] {
		return fmt.Errorf("%q must end in reconfigure, restart or reload", endpoint)
	}
	return nil
}

func settingsResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages the declared keys of any OPNsense MVC settings singleton by model path " +
			"(`<module>/<controller>`, read with `<path>/get` and written with `<path>/set`), then calls the " +
			"configured `apply` endpoints, if any. Only the declared keys are written and read back, so undeclared " +
			"live settings never show as drift.\n\n" +
			"**Adoption:** there is no import. Create adopts the singleton: it writes the declared keys that " +
			"differ from the live values and applies only when something changed.\n\n" +
			"**Destroy:** singletons cannot be destroyed. Destroy removes the resource from state only and " +
			"leaves the live settings as they are.\n\n" +
			"Do not declare secret keys: values appear in plan output and state. Write-only fields are not supported: " +
			"a written key that reads back empty is an error.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The settings path.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"path": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Model path of the settings singleton, for example `mdnsrepeater/settings`.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(pathPattern, "must look like `module/controller`"),
				},
			},
			"model_key": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Top-level key of the model in the `get` response and the `set` payload, for example `mdnsrepeater`.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(modelKeyPattern, "must be a plain model key"),
				},
			},
			"values": schema.MapAttribute{
				Required:    true,
				ElementType: types.StringType,
				MarkdownDescription: "Model node paths mapped to their values, dotted only where the model nests (for example `enabled` or `interfaces`). " +
					"List fields are comma-separated option keys; they compare as sets, so their order is no diff.",
				Validators: []validator.Map{
					mapvalidator.SizeAtLeast(1),
					mapvalidator.KeysAre(stringvalidator.RegexMatches(valueKeyPattern, "must be a model node path")),
				},
			},
			"applied": schema.BoolAttribute{
				Computed: true,
				MarkdownDescription: "`false` when the settings were saved but an apply endpoint failed. It is planned as unknown " +
					"while `false`, so the next apply calls the apply endpoints again without writing the values.",
			},
			"apply": schema.ListAttribute{
				Optional:    true,
				ElementType: types.StringType,
				MarkdownDescription: "Endpoints POSTed in order after a change, for example `mdnsrepeater/service/reconfigure`. " +
					"Optional: leave it out, or empty, for a model whose `set` applies itself (for example `core/firmware`); " +
					"the resource then calls nothing after the write. " +
					"Each must be in the module of `path` and end in `reconfigure`, `restart` or `reload`, " +
					"and answer `{\"status\":\"ok\"}` or a `result` that names no failure.",
				Validators: []validator.List{
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(applyPattern, "must look like `module/controller/action`")),
				},
			},
		},
	}
}
