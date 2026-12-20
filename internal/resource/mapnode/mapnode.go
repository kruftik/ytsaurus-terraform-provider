package mapnode

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/cypressnode"
)

type mapNodeResource struct {
	client yt.Client
}

var (
	_ resource.Resource                = &mapNodeResource{}
	_ resource.ResourceWithConfigure   = &mapNodeResource{}
	_ resource.ResourceWithImportState = &mapNodeResource{}
)

type MapNodeModel struct {
	ID         types.String `tfsdk:"id"`
	Path       types.String `tfsdk:"path"`
	Account    types.String `tfsdk:"account"`
	InheritACL types.Bool   `tfsdk:"inherit_acl"`
	ACL        types.List   `tfsdk:"acl"`
	Opaque     types.Bool   `tfsdk:"opaque"`
}

func NewMapNodeResource() resource.Resource {
	return &mapNodeResource{}
}

func (r *mapNodeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_map_node"
}

func (r *mapNodeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = cypressnode.Schema(map[string]schema.Attribute{
		"inherit_acl": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			Default:  booldefault.StaticBool(true),
			PlanModifiers: []planmodifier.Bool{
				boolplanmodifier.UseStateForUnknown(),
			},
			Description: "Enable or disable ACL inheritance from an object's parents.",
		},
		"opaque": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			Default:  booldefault.StaticBool(false),
			PlanModifiers: []planmodifier.Bool{
				boolplanmodifier.UseStateForUnknown(),
			},
			Description: "Defines the 'transparency' of an object. Opaque will not show the contents of the object for implicit get requests if set to True.. False by default.",
		},
	})
}

func (r *mapNodeResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	r.client = req.ProviderData.(yt.Client)
}

func (r *mapNodeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan MapNodeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	commonState, diags := cypressnode.Create(ctx, r.client, "map_node", yt.NodeMap, plan.commonModel(), plan.createExtraAttributes())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	state := mapNodeModelFromCommon(commonState, plan.InheritACL, plan.Opaque)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *mapNodeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var currentState MapNodeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &currentState)...)
	if resp.Diagnostics.HasError() {
		return
	}

	commonState, exists, diags := cypressnode.Read(ctx, r.client, "map_node", currentState.commonModel())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !exists {
		resp.State.RemoveResource(ctx)
		return
	}

	inheritACL, opaque, err := r.readMapNodeAttributes(ctx, currentState.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading map_node attributes",
			fmt.Sprintf("Could not read map_node attributes, unexpected error: %q", err.Error()),
		)
		return
	}

	state := mapNodeModelFromCommon(commonState, inheritACL, opaque)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *mapNodeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan MapNodeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state MapNodeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(cypressnode.Update(ctx, r.client, "map_node", state.commonModel(), plan.commonModel(), plan.updateExtraAttributes(state))...)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *mapNodeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state MapNodeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(cypressnode.Delete(ctx, r.client, "map_node", state.ID.ValueString())...)
}

func (r *mapNodeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cypressnode.ImportState(ctx, r.client, "map_node", req, resp)
}

func (r *mapNodeResource) readMapNodeAttributes(ctx context.Context, objectID string) (types.Bool, types.Bool, error) {
	p := ypath.Path(fmt.Sprintf("#%s", objectID))

	var inheritACL bool
	if err := r.client.GetNode(ctx, p.Attr("inherit_acl"), &inheritACL, nil); err != nil {
		return types.BoolUnknown(), types.BoolUnknown(), err
	}

	var opaque bool
	if err := r.client.GetNode(ctx, p.Attr("opaque"), &opaque, nil); err != nil {
		return types.BoolUnknown(), types.BoolUnknown(), err
	}

	return types.BoolValue(inheritACL), types.BoolValue(opaque), nil
}

func (m MapNodeModel) commonModel() cypressnode.Model {
	return cypressnode.Model{
		ID:      m.ID,
		Path:    m.Path,
		Account: m.Account,
		ACL:     m.ACL,
	}
}

func (m MapNodeModel) createExtraAttributes() map[string]interface{} {
	attrs := map[string]interface{}{
		"opaque": m.Opaque.ValueBool(),
	}
	if !m.InheritACL.ValueBool() {
		attrs["inherit_acl"] = m.InheritACL.ValueBool()
	}
	return attrs
}

func (m MapNodeModel) updateExtraAttributes(state MapNodeModel) map[string]interface{} {
	attrs := map[string]interface{}{
		"opaque": m.Opaque.ValueBool(),
	}
	if !m.InheritACL.Equal(state.InheritACL) {
		attrs["inherit_acl"] = m.InheritACL.ValueBool()
	}
	return attrs
}

func mapNodeModelFromCommon(common cypressnode.Model, inheritACL types.Bool, opaque types.Bool) MapNodeModel {
	return MapNodeModel{
		ID:         common.ID,
		Path:       common.Path,
		Account:    common.Account,
		InheritACL: inheritACL,
		ACL:        common.ACL,
		Opaque:     opaque,
	}
}
