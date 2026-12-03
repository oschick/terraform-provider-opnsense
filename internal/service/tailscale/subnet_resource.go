package tailscale

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/opnsense"
	"github.com/browningluke/opnsense-go/pkg/tailscale"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &subnetResource{}
var _ resource.ResourceWithConfigure = &subnetResource{}
var _ resource.ResourceWithImportState = &subnetResource{}

func newSubnetResource() resource.Resource {
	return &subnetResource{}
}

// subnetResource defines the resource implementation.
type subnetResource struct {
	client opnsense.Client
}

// subnetResourceModel describes the resource data model.
type subnetResourceModel struct {
	Subnet      types.String `tfsdk:"subnet"`
	Description types.String `tfsdk:"description"`

	Id types.String `tfsdk:"id"`
}

func (r *subnetResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tailscale_subnet"
}

func (r *subnetResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = subnetResourceSchema()
}

func subnetResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Subnet routes advertised by the Tailscale plugin (os-tailscale). Import takes the UUID of the subnet.\n\n" +
			"~> **Every create, update or delete restarts tailscaled.** The plugin reconfigures with a forced restart: `tailscale0` is destroyed and `tailscale up` runs again, " +
			"so the tailnet drops for a few seconds. The node is not logged in again.\n\n" +
			"~> **Apply from the LAN with Tailscale off on the operator machine.** Over the tailnet the API answers 403 and the restart cuts its own request (homelab-infra#1507).\n\n" +
			"~> **Writes are verified.** After every write the provider reads the subnet back and fails when OPNsense returned different values for `subnet` or `description`.\n\n" +
			"~> **A failed reconfigure leaves no diff.** If the save succeeds but the reconfigure fails, the subnet is stored, so a later plan of an update or delete shows no change. Check `tailscale/status` after every apply.\n\n" +
			"-> **Approval.** Advertised routes stay pending until they are approved in the tailnet admin console, unless `autoApprovers` in the tailnet policy covers them.\n\n" +
			"~> **Protect live subnets.** Removing a subnet withdraws the route from the tailnet; set `lifecycle { prevent_destroy = true }` on subnets that are in use.\n\n" +
			"The plugin settings singleton and `loginServer` are managed with `opnsense_settings` (`tailscale/settings` with `model_key = \"settings\"`, " +
			"`tailscale/authentication` with `model_key = \"authentication\"`, apply endpoint `tailscale/service/reconfigure`). `preAuthKey` stays unmanaged: " +
			"it is only used while the node is not logged in.",

		Attributes: map[string]schema.Attribute{
			"subnet": schema.StringAttribute{
				MarkdownDescription: "Subnet to advertise, in canonical CIDR form with zero host bits, IPv4 or IPv6 and lowercase, for example `192.0.2.0/24`. " +
					"`any`, a `/0` prefix and anything overlapping the Tailscale 4via6 range `fd7a:115c:a1e0:b1a::/64` are rejected (4via6 is not supported). Changing it updates the subnet in place.",
				Required:   true,
				Validators: []validator.String{canonicalCIDR{}},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description for your reference. Unset keeps the live value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the subnet.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// canonicalCIDR accepts only an IPv4 or IPv6 prefix that is already in its
// canonical, masked, lowercase form and is not a default route. OPNsense's own
// field is strict about host bits and accepts `any`, which would advertise
// everything.
type canonicalCIDR struct{}

func (canonicalCIDR) Description(context.Context) string {
	return "value must be a canonical, lowercase CIDR with zero host bits and a prefix length above 0"
}

func (v canonicalCIDR) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (canonicalCIDR) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if msg := cidrProblem(req.ConfigValue.ValueString()); msg != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid subnet", msg)
	}
}

// via6 is Tailscale's 4via6 range. `tailscale up` validates every route inside it
// as a 4via6 prefix (a /96 or longer with a site ID of at most 0xffff) and fails
// the whole advertise-routes list on one bad value.
var via6 = netip.MustParsePrefix("fd7a:115c:a1e0:b1a::/64")

// cidrProblem returns why s is not an acceptable subnet, or "" when it is.
func cidrProblem(s string) string {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return fmt.Sprintf("Expected an IPv4 or IPv6 CIDR such as 192.0.2.0/24, got %q.", s)
	}
	if p.Bits() == 0 {
		return fmt.Sprintf("A /0 prefix would advertise every route, got %q.", s)
	}
	if via6.Overlaps(p) {
		return fmt.Sprintf("%q overlaps the Tailscale 4via6 range %s, which this resource does not support: tailscale rejects such routes and then applies no subnet or settings change.", s, via6)
	}
	if canon := p.Masked().String(); canon != s {
		return fmt.Sprintf("Expected the canonical form %q (zero host bits, lowercase), got %q.", canon, s)
	}
	return ""
}

func (r *subnetResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	apiClient, ok := req.ProviderData.(*api.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *api.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}

	r.client = opnsense.NewClient(apiClient)
}

func convertSubnetSchemaToStruct(d *subnetResourceModel) *tailscale.Subnet {
	return &tailscale.Subnet{
		Subnet:      d.Subnet.ValueString(),
		Description: d.Description.ValueString(),
	}
}

func convertSubnetStructToSchema(d *tailscale.Subnet, id string) *subnetResourceModel {
	return &subnetResourceModel{
		Subnet:      types.StringValue(d.Subnet),
		Description: types.StringValue(d.Description),
		Id:          types.StringValue(id),
	}
}

// readBack fetches the live subnet after a write and checks it against what was
// sent. OPNsense can answer "saved" without changing anything, so a differing
// field means the write was a silent no-op. Only field names are reported.
func (r *subnetResource) readBack(ctx context.Context, id string, sent *tailscale.Subnet) (*subnetResourceModel, error) {
	live, err := r.client.Tailscale().GetSubnet(ctx, id)
	if err != nil {
		return nil, err
	}
	model := convertSubnetStructToSchema(live, id)
	if sent != nil {
		var diff []string
		if live.Subnet != sent.Subnet {
			diff = append(diff, "subnet")
		}
		if live.Description != sent.Description {
			diff = append(diff, "description")
		}
		if len(diff) > 0 {
			return model, fmt.Errorf("OPNsense saved the subnet but returned different values for: %s; the write did not take effect", strings.Join(diff, ", "))
		}
	}
	return model, nil
}

func (r *subnetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data subnetResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sent := convertSubnetSchemaToStruct(&data)
	id, err := r.client.Tailscale().AddSubnet(ctx, sent)

	// When the read-back fails, state takes what was sent so the created subnet stays tracked.
	if id != "" {
		state, readErr := r.readBack(ctx, id, sent)
		if state == nil {
			state = convertSubnetStructToSchema(sent, id)
		}
		if err == nil {
			err = readErr
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create subnet, got error: %s", err))
		return
	}

	tflog.Trace(ctx, "created a resource")
}

func (r *subnetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var idAttr types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &idAttr)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.readBack(ctx, idAttr.ValueString(), nil)
	if err != nil {
		var notFoundError *errs.NotFoundError
		if errors.As(err, &notFoundError) {
			tflog.Warn(ctx, "subnet not present in remote, removing from state")
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read subnet, got error: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *subnetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data subnetResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := data.Id.ValueString()

	sent := convertSubnetSchemaToStruct(&data)
	if err := r.client.Tailscale().UpdateSubnet(ctx, id, sent); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update subnet, got error: %s", err))
		return
	}

	model, err := r.readBack(ctx, id, sent)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to verify subnet after update, got error: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func (r *subnetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var idAttr types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &idAttr)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.Tailscale().DeleteSubnet(ctx, idAttr.ValueString()); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete subnet, got error: %s", err))
	}
}

// ImportState takes the UUID of a stored subnet and makes no API call.
func (r *subnetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !tools.IsUUID(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID", fmt.Sprintf("Expected the UUID of a Tailscale subnet, got %q.", req.ID))
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
