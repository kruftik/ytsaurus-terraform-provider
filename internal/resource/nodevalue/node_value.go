package nodevalue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	tfpath "github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yson"
	"go.ytsaurus.tech/yt/go/yt"
	"go.ytsaurus.tech/yt/go/yterrors"

	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

const nodeValueOriginalValueStateKey = "original_value"

type nodeValueClient interface {
	NodeExists(ctx context.Context, path ypath.YPath, options *yt.NodeExistsOptions) (bool, error)
	GetNode(ctx context.Context, path ypath.YPath, result any, options *yt.GetNodeOptions) error
	SetNode(ctx context.Context, path ypath.YPath, value any, options *yt.SetNodeOptions) error
	RemoveNode(ctx context.Context, path ypath.YPath, options *yt.RemoveNodeOptions) error
}

type privateStateGetter interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}

type privateStateSetter interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}

type nodeValueOriginalValue struct {
	Exists bool `yson:"exists"`
	Value  any  `yson:"value"`
}

type nodeValueResource struct {
	client nodeValueClient
}

var (
	_ resource.Resource                = &nodeValueResource{}
	_ resource.ResourceWithConfigure   = &nodeValueResource{}
	_ resource.ResourceWithImportState = &nodeValueResource{}
)

type NodeValueModel struct {
	ID        types.String  `tfsdk:"id"`
	Path      types.String  `tfsdk:"path"`
	Value     types.Dynamic `tfsdk:"value"`
	Recursive types.Bool    `tfsdk:"recursive"`
}

func NewNodeValueResource() resource.Resource {
	return &nodeValueResource{}
}

func (r *nodeValueResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_value"
}

func (r *nodeValueResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.client = req.ProviderData.(yt.Client)
}

func (r *nodeValueResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sets the value of an existing YTsaurus node.\n\n" +
			"On create, the resource stores the original target value in Terraform private state under `original_value`. " +
			"On destroy it restores the original value, or removes the target if Terraform created it with `recursive = true`.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "ObjectID in the YTsaurus cluster, can be found in object's @id attribute. For value paths without @id, the resource path is used.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"path": schema.StringAttribute{
				Required:    true,
				Description: "Absolute path of the existing YTsaurus node.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"value": schema.DynamicAttribute{
				Required:    true,
				Description: "Node value. Supports primitive values, lists, objects, and top-level null, which is written as a YTsaurus entity/null.",
			},
			"recursive": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "If true, skip the node existence check, check the parent path existence, and pass recursive=true to YTsaurus SetNode.",
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *nodeValueResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan NodeValueModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := ypath.Path(plan.Path.ValueString())
	recursive := recursiveEnabled(plan)
	if recursive {
		if ok := r.parentNodeExists(ctx, p, "creating node_value", resp.Diagnostics.AddError); !ok {
			return
		}
	} else {
		if ok := r.nodeExists(ctx, p, "creating node_value", resp.Diagnostics.AddError); !ok {
			return
		}
	}

	resp.Diagnostics.Append(r.saveOriginalValue(ctx, p, resp.Private)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.setValue(ctx, p, plan.Value, recursive); err != nil {
		resp.Diagnostics.AddError(
			"Error creating node_value",
			fmt.Sprintf("Could not set node %q value, unexpected error: %q", p.String(), err.Error()),
		)
		return
	}

	state, diags := r.stateWithValue(ctx, p, plan.Path.ValueString(), plan.Value, plan.Recursive)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *nodeValueResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state NodeValueModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := targetPath(state)
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading node_value",
			fmt.Sprintf("Could not check node %q, unexpected error: %q", p.String(), err.Error()),
		)
		return
	}
	if !ok {
		preserveState, valDiags := preserveMissingValueState(ctx, req.Private)
		resp.Diagnostics.Append(valDiags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if preserveState {
			resp.Diagnostics.AddWarning(
				"Missing node_value target",
				fmt.Sprintf("The node %q does not exist, but the resource has a saved original value that must be preserved for destroy-time restoration.", p.String()),
			)
			return
		}
		resp.State.RemoveResource(ctx)
		return
	}

	newState, diags := r.stateWithValue(ctx, p, state.Path.ValueString(), state.Value, state.Recursive)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, newState)...)
}

func (r *nodeValueResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan NodeValueModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state NodeValueModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !plan.Path.Equal(state.Path) {
		resp.Diagnostics.AddError(
			"Error updating node_value",
			"Builtin attribute 'path' cannot be updated, please delete and recreate the node_value resource.",
		)
		return
	}

	p := targetPath(state)
	recursive := recursiveEnabled(plan)
	if recursive {
		if ok := r.parentNodeExists(ctx, ypath.Path(plan.Path.ValueString()), "updating node_value", resp.Diagnostics.AddError); !ok {
			return
		}
	} else {
		if ok := r.nodeExists(ctx, p, "updating node_value", resp.Diagnostics.AddError); !ok {
			return
		}
	}

	resp.Diagnostics.Append(r.saveOriginalValueIfMissing(ctx, p, req.Private, resp.Private)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.setValue(ctx, p, plan.Value, recursive); err != nil {
		resp.Diagnostics.AddError(
			"Error updating node_value",
			fmt.Sprintf("Could not set node %q value, unexpected error: %q", p.String(), err.Error()),
		)
		return
	}

	stateWithValue, diags := r.stateWithValue(ctx, p, plan.Path.ValueString(), plan.Value, plan.Recursive)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, stateWithValue)...)
}

func (r *nodeValueResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state NodeValueModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := targetPath(state)
	resp.Diagnostics.Append(r.deleteValue(ctx, p, req.Private)...)
}

func (r *nodeValueResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, tfpath.Root("path"), req.ID)...)
}

func (r *nodeValueResource) nodeExists(ctx context.Context, p ypath.Path, operation string, addError func(string, string)) bool {
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf("Could not check node %q, unexpected error: %q", p.String(), err.Error()),
		)
		return false
	}
	if !ok {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf("The node %q does not exist.", p.String()),
		)
		return false
	}
	return true
}

func (r *nodeValueResource) parentNodeExists(ctx context.Context, p ypath.Path, operation string, addError func(string, string)) bool {
	parent, _, err := ypath.Split(p)
	if err != nil {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf("Could not parse node path %q, unexpected error: %q", p.String(), err.Error()),
		)
		return false
	}

	ok, err := r.client.NodeExists(ctx, parent, nil)
	if err != nil {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf("Could not check parent node %q, unexpected error: %q", parent.String(), err.Error()),
		)
		return false
	}
	if !ok {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf("The parent node %q does not exist.", parent.String()),
		)
		return false
	}
	return true
}

func (r *nodeValueResource) setValue(ctx context.Context, p ypath.Path, value types.Dynamic, recursive bool) error {
	goValue, managed, diags := dynamic.ValueToGoIncludingNull(ctx, value)
	if diags.HasError() {
		return errors.New(diags[0].Detail())
	}
	if !managed {
		return nil
	}

	var opts *yt.SetNodeOptions
	if recursive {
		opts = &yt.SetNodeOptions{Recursive: true}
	}

	return r.client.SetNode(ctx, p, goValue, opts)
}

func (r *nodeValueResource) saveOriginalValue(ctx context.Context, p ypath.Path, private privateStateSetter) diag.Diagnostics {
	var diags diag.Diagnostics

	original, err := r.readOriginalValue(ctx, p)
	if err != nil {
		diags.AddError(
			"Error saving original node_value",
			fmt.Sprintf("Could not read original node %q value, unexpected error: %q", p.String(), err.Error()),
		)
		return diags
	}

	diags.Append(setOriginalValue(ctx, private, original)...)
	return diags
}

func (r *nodeValueResource) saveOriginalValueIfMissing(ctx context.Context, p ypath.Path, private privateStateGetter, nextPrivate privateStateSetter) diag.Diagnostics {
	_, ok, diags := getOriginalValue(ctx, private)
	if diags.HasError() || ok {
		return diags
	}

	return r.saveOriginalValue(ctx, p, nextPrivate)
}

func preserveMissingValueState(ctx context.Context, private privateStateGetter) (bool, diag.Diagnostics) {
	original, ok, diags := getOriginalValue(ctx, private)
	if diags.HasError() {
		return false, diags
	}
	return ok && original.Exists, diags
}

func (r *nodeValueResource) readOriginalValue(ctx context.Context, p ypath.Path) (nodeValueOriginalValue, error) {
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		return nodeValueOriginalValue{}, err
	}
	if !ok {
		return nodeValueOriginalValue{Exists: false}, nil
	}

	var value any
	if err := r.client.GetNode(ctx, p, &value, nil); err != nil {
		return nodeValueOriginalValue{}, err
	}

	return nodeValueOriginalValue{
		Exists: true,
		Value:  value,
	}, nil
}

func (r *nodeValueResource) deleteValue(ctx context.Context, p ypath.Path, private privateStateGetter) diag.Diagnostics {
	var diags diag.Diagnostics

	original, ok, valDiags := getOriginalValue(ctx, private)
	diags.Append(valDiags...)
	if diags.HasError() || !ok {
		return diags
	}

	if original.Exists {
		if err := r.client.SetNode(ctx, p, original.Value, nil); err != nil {
			diags.AddError(
				"Error deleting node_value",
				fmt.Sprintf("Could not restore node %q original value, unexpected error: %q", p.String(), err.Error()),
			)
		}
		return diags
	}

	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		diags.AddError(
			"Error deleting node_value",
			fmt.Sprintf("Could not check node %q, unexpected error: %q", p.String(), err.Error()),
		)
		return diags
	}
	if !ok {
		return diags
	}

	// Recursive: the node (and thus its whole subtree) was created by
	// terraform; plain removal fails on non-empty composite values.
	if err := r.client.RemoveNode(ctx, p, &yt.RemoveNodeOptions{Recursive: true}); err != nil {
		diags.AddError(
			"Error deleting node_value",
			fmt.Sprintf("Could not remove node %q value, unexpected error: %q", p.String(), err.Error()),
		)
	}
	return diags
}

func setOriginalValue(ctx context.Context, private privateStateSetter, original nodeValueOriginalValue) diag.Diagnostics {
	var diags diag.Diagnostics

	payload, err := yson.Marshal(original)
	if err != nil {
		diags.AddError(
			"Error saving original node_value",
			fmt.Sprintf("Could not encode original value, unexpected error: %q", err.Error()),
		)
		return diags
	}

	// Private state only accepts valid JSON, so the YSON text is wrapped in a
	// JSON string instead of being stored raw (YSON would lose fidelity if
	// converted to JSON values directly).
	jsonPayload, err := json.Marshal(string(payload))
	if err != nil {
		diags.AddError(
			"Error saving original node_value",
			fmt.Sprintf("Could not encode original value envelope, unexpected error: %q", err.Error()),
		)
		return diags
	}

	diags.Append(private.SetKey(ctx, nodeValueOriginalValueStateKey, jsonPayload)...)
	return diags
}

func getOriginalValue(ctx context.Context, private privateStateGetter) (nodeValueOriginalValue, bool, diag.Diagnostics) {
	var diags diag.Diagnostics

	payload, valDiags := private.GetKey(ctx, nodeValueOriginalValueStateKey)
	diags.Append(valDiags...)
	if diags.HasError() || payload == nil {
		return nodeValueOriginalValue{}, false, diags
	}

	var ysonText string
	if err := json.Unmarshal(payload, &ysonText); err != nil {
		diags.AddError(
			"Error reading original node_value",
			fmt.Sprintf("Could not decode original value envelope, unexpected error: %q", err.Error()),
		)
		return nodeValueOriginalValue{}, false, diags
	}

	var original nodeValueOriginalValue
	if err := yson.Unmarshal([]byte(ysonText), &original); err != nil {
		diags.AddError(
			"Error reading original node_value",
			fmt.Sprintf("Could not decode original value, unexpected error: %q", err.Error()),
		)
		return nodeValueOriginalValue{}, false, diags
	}

	return original, true, diags
}

func (r *nodeValueResource) stateWithValue(ctx context.Context, p ypath.Path, nodePath string, previousValue types.Dynamic, recursive types.Bool) (NodeValueModel, diag.Diagnostics) {
	var diags diag.Diagnostics

	id, idDiags := readNodeValueID(ctx, r.client, p, nodePath)
	diags.Append(idDiags...)
	if diags.HasError() {
		return NodeValueModel{}, diags
	}

	var value any
	if err := r.client.GetNode(ctx, p, &value, nil); err != nil {
		diags.AddError(
			"Error reading node_value",
			fmt.Sprintf("Could not read node %q value, unexpected error: %q", p.String(), err.Error()),
		)
		return NodeValueModel{}, diags
	}

	tfValue, valDiags := dynamic.ValueFromGoMatching(value, previousValue)
	diags.Append(valDiags...)
	if diags.HasError() {
		return NodeValueModel{}, diags
	}

	return NodeValueModel{
		ID:        types.StringValue(id),
		Path:      types.StringValue(nodePath),
		Value:     tfValue,
		Recursive: normalizeRecursive(recursive),
	}, diags
}

func readNodeValueID(ctx context.Context, client nodeValueClient, p ypath.Path, nodePath string) (string, diag.Diagnostics) {
	var diags diag.Diagnostics

	var id string
	if err := client.GetNode(ctx, p.Attr("id"), &id, nil); err != nil {
		if missingIDAttribute(err) {
			return nodePath, diags
		}

		diags.AddError(
			"Error reading node_value",
			fmt.Sprintf("Could not read node %q id, unexpected error: %q", p.String(), err.Error()),
		)
		return "", diags
	}

	return id, diags
}

func targetPath(m NodeValueModel) ypath.Path {
	if !m.ID.IsNull() && !m.ID.IsUnknown() && m.ID.ValueString() != "" {
		if !pathLikeID(m.ID.ValueString()) {
			return ypath.Path(fmt.Sprintf("#%s", m.ID.ValueString()))
		}
	}
	return ypath.Path(m.Path.ValueString())
}

func missingIDAttribute(err error) bool {
	return yterrors.ContainsErrorCode(err, yterrors.CodeNoSuchAttribute) ||
		strings.Contains(err.Error(), `attribute "id" is not found`)
}

func pathLikeID(id string) bool {
	return strings.HasPrefix(id, "/") ||
		strings.HasPrefix(id, "#") ||
		strings.HasPrefix(id, "<")
}

func recursiveEnabled(m NodeValueModel) bool {
	return !m.Recursive.IsNull() && !m.Recursive.IsUnknown() && m.Recursive.ValueBool()
}

func normalizeRecursive(value types.Bool) types.Bool {
	if value.IsNull() || value.IsUnknown() {
		return types.BoolValue(false)
	}
	return value
}
