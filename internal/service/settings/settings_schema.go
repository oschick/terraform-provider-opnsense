package settings

import (
	"context"
	"regexp"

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

// alwaysTrue plans `applied` as true, so a state with applied = false shows a
// diff and the next apply retries the apply endpoints.
type alwaysTrue struct{}

func (alwaysTrue) Description(context.Context) string { return "Always plans true." }
func (m alwaysTrue) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}
func (alwaysTrue) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	resp.PlanValue = types.BoolValue(true)
}

func settingsResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages the declared keys of any OPNsense MVC settings singleton by model path " +
			"(`<module>/<controller>`, read with `<path>/get` and written with `<path>/set`), then calls the " +
			"configured `apply` endpoints. Only the declared keys are written and read back, so undeclared " +
			"live settings never show as drift.\n\n" +
			"**Adoption:** there is no import. Create adopts the singleton: it writes the declared keys that " +
			"differ from the live values and applies only when something changed.\n\n" +
			"**Destroy:** singletons cannot be destroyed. Destroy removes the resource from state only and " +
			"leaves the live settings as they are.\n\n" +
			"Do not declare secret keys: values appear in plan output and state.",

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
				MarkdownDescription: "`false` when the settings were saved but an apply endpoint failed. The next apply then " +
					"calls the apply endpoints again without writing the values.",
				PlanModifiers: []planmodifier.Bool{alwaysTrue{}},
			},
			"apply": schema.ListAttribute{
				Optional:    true,
				ElementType: types.StringType,
				MarkdownDescription: "Endpoints POSTed in order after a change, for example `mdnsrepeater/service/reconfigure`. " +
					"Each must answer `{\"status\":\"ok\"}` or a `result` that names no failure.",
				Validators: []validator.List{
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(applyPattern, "must look like `module/controller/action`")),
				},
			},
		},
	}
}
