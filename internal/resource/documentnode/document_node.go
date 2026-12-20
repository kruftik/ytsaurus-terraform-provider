package documentnode

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/cypressnode"
	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

type documentResource struct {
	client cypressnode.Client
}

var (
	_ resource.Resource                = &documentResource{}
	_ resource.ResourceWithConfigure   = &documentResource{}
	_ resource.ResourceWithImportState = &documentResource{}
)

type DocumentModel struct {
	ID      types.String  `tfsdk:"id"`
	Path    types.String  `tfsdk:"path"`
	Account types.String  `tfsdk:"account"`
	ACL     types.List    `tfsdk:"acl"`
	Value   types.Dynamic `tfsdk:"value"`
}

func NewDocumentResource() resource.Resource {
	return &documentResource{}
}

func (r *documentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_document"
}

func (r *documentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = cypressnode.Schema(map[string]schema.Attribute{
		"value": schema.DynamicAttribute{
			Optional:    true,
			Description: "Document value. Supports primitive values, lists, and objects. When omitted or set to top-level null, the provider does not manage the document contents.",
		},
	})
	resp.Schema.MarkdownDescription = "When `value` is omitted or set to top-level `null`, the provider does not manage the document contents."
}

func (r *documentResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	r.client = req.ProviderData.(yt.Client)
}

func (r *documentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan DocumentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	commonState, diags := cypressnode.Create(ctx, r.client, "document", yt.NodeDocument, plan.commonModel(), nil)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.setCreatedValue(ctx, commonState.ID.ValueString(), plan.Path.ValueString(), plan.Value); err != nil {
		resp.Diagnostics.AddError(
			"Error creating document",
			fmt.Sprintf("Could not set document value, unexpected error: %q", err.Error()),
		)
		return
	}

	state := documentModelFromCommon(commonState, plan.Value)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *documentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state DocumentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	commonState, exists, diags := cypressnode.Read(ctx, r.client, "document", state.commonModel())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !exists {
		resp.State.RemoveResource(ctx)
		return
	}

	nextState := documentModelFromCommon(commonState, state.Value)
	if !state.Value.IsNull() {
		value, valueDiags := r.readValue(ctx, state.ID.ValueString(), state.Value)
		resp.Diagnostics.Append(valueDiags...)
		if resp.Diagnostics.HasError() {
			return
		}
		nextState.Value = value
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, nextState)...)
}

func (r *documentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan DocumentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state DocumentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(cypressnode.Update(ctx, r.client, "document", state.commonModel(), plan.commonModel(), nil)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.setValue(ctx, state.ID.ValueString(), plan.Value); err != nil {
		resp.Diagnostics.AddError(
			"Error updating document",
			fmt.Sprintf("Could not set document value, unexpected error: %q", err.Error()),
		)
		return
	}

	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *documentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state DocumentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(cypressnode.Delete(ctx, r.client, "document", state.ID.ValueString())...)
}

func (r *documentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cypressnode.ImportState(ctx, r.client, "document", req, resp)
}

func (r *documentResource) setValue(ctx context.Context, objectID string, value types.Dynamic) error {
	goValue, managed, diags := dynamic.ValueToGo(ctx, value)
	if diags.HasError() {
		return errors.New(diags[0].Detail())
	}
	if !managed {
		return nil
	}

	p := ypath.Path(fmt.Sprintf("#%s", objectID))
	return r.client.SetNode(ctx, p, goValue, nil)
}

func (r *documentResource) setCreatedValue(ctx context.Context, objectID string, nodePath string, value types.Dynamic) error {
	if err := r.setValue(ctx, objectID, value); err != nil {
		if cleanupErr := r.client.RemoveNode(ctx, ypath.Path(nodePath), nil); cleanupErr != nil {
			return fmt.Errorf("%w. Also could not remove created document %q: %v", err, nodePath, cleanupErr)
		}
		return err
	}
	return nil
}

func (r *documentResource) readValue(ctx context.Context, objectID string, previousValue types.Dynamic) (types.Dynamic, diag.Diagnostics) {
	var diags diag.Diagnostics
	var value any

	p := ypath.Path(fmt.Sprintf("#%s", objectID))
	if err := r.client.GetNode(ctx, p, &value, nil); err != nil {
		diags.AddError(
			"Error reading document value",
			fmt.Sprintf("Could not read document %q, unexpected error: %q", p.String(), err.Error()),
		)
		return types.DynamicUnknown(), diags
	}

	return dynamic.ValueFromGoMatching(value, previousValue)
}

func (m DocumentModel) commonModel() cypressnode.Model {
	return cypressnode.Model{
		ID:      m.ID,
		Path:    m.Path,
		Account: m.Account,
		ACL:     m.ACL,
	}
}

func documentModelFromCommon(common cypressnode.Model, value types.Dynamic) DocumentModel {
	return DocumentModel{
		ID:      common.ID,
		Path:    common.Path,
		Account: common.Account,
		ACL:     common.ACL,
		Value:   value,
	}
}
