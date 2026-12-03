package acmeclient

import (
	"context"

	"github.com/browningluke/opnsense-go/pkg/acmeclient"
	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/terraform-provider-opnsense/internal/tools"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &actionResource{}
var _ resource.ResourceWithConfigure = &actionResource{}
var _ resource.ResourceWithImportState = &actionResource{}

// actionResource defines the resource implementation.
type actionResource struct {
	*crud[acmeclient.Action, actionResourceModel]
}

func newActionResource() resource.Resource {
	return &actionResource{&crud[acmeclient.Action, actionResourceModel]{
		kind: "action",
		add: func(ctx context.Context, c *acmeclient.Controller, s *acmeclient.Action) (string, error) {
			return c.AddAction(ctx, s)
		},
		get: func(ctx context.Context, c *acmeclient.Controller, id string) (*acmeclient.Action, error) {
			return c.GetAction(ctx, id)
		},
		update: func(ctx context.Context, c *acmeclient.Controller, id string, s *acmeclient.Action) error {
			return c.UpdateAction(ctx, id, s)
		},
		del: func(ctx context.Context, c *acmeclient.Controller, id string) error {
			return c.DeleteAction(ctx, id)
		},
		toStruct: convertActionSchemaToStruct,
		toModel:  convertActionStructToSchema,
	}}
}

func (r *actionResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_acmeclient_action"
}

func (r *actionResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = actionResourceSchema()
}

// actionResourceModel describes the resource data model: the type only. The
// per-type fields of core (SFTP, SSH and the upload targets) are not mapped.
type actionResourceModel struct {
	Enabled     types.Bool   `tfsdk:"enabled"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Type        types.String `tfsdk:"type"`

	Id types.String `tfsdk:"id"`
}

func actionResourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "ACME client (os-acme-client) automation actions that run after a certificate is issued or renewed. " +
			"Only the action type is mapped, which covers types without extra settings such as `configd_restart_gui`. " +
			"The per-type fields (SFTP, SSH and the upload targets) are not part of this resource, and the provider never sends them, so an object that uses them keeps those values. " +
			"Saving an action never runs it.\n\n" +
			"Import takes the UUID of the action.\n\n" +
			"~> **Writes are verified.** After every write the provider reads the action back and fails when OPNsense returned different values for the mapped fields.",

		Attributes: map[string]schema.Attribute{
			"enabled":     enabledAttr("action"),
			"name":        reqString("Action name, 1 to 255 characters."),
			"description": optString("Description for your reference, 1 to 255 characters."),
			"type":        reqString("Action type, e.g. `configd_restart_gui` (restart the OPNsense web UI), `configd_restart_haproxy`, `configd_restart_nginx`, `configd_reload_caddy` or `configd_generic`."),
			"id":          idAttr("action"),
		},
	}
}

func convertActionSchemaToStruct(d *actionResourceModel) *acmeclient.Action {
	return &acmeclient.Action{
		Enabled:     tools.BoolToString(d.Enabled.ValueBool()),
		Name:        d.Name.ValueString(),
		Description: d.Description.ValueString(),
		Type:        api.SelectedMap(d.Type.ValueString()),
	}
}

func convertActionStructToSchema(d *acmeclient.Action, id string) *actionResourceModel {
	return &actionResourceModel{
		Enabled:     types.BoolValue(tools.StringToBool(d.Enabled)),
		Name:        types.StringValue(d.Name),
		Description: types.StringValue(d.Description),
		Type:        types.StringValue(d.Type.String()),
		Id:          types.StringValue(id),
	}
}
