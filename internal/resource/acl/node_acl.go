package acl

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	tfpath "github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

const (
	nodeACLAttributeName      = "acl"
	nodeACLCreatedACLStateKey = "created_acl"
)

type privateStateGetter interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}

type privateStateSetter interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}

type nodeACLResource struct {
	client yt.Client
}

type nodeACLLockEntry struct {
	mu   sync.Mutex
	refs int
}

type nodeACLLockMap struct {
	mu    sync.Mutex
	locks map[string]*nodeACLLockEntry
}

var (
	_ resource.Resource                = &nodeACLResource{}
	_ resource.ResourceWithConfigure   = &nodeACLResource{}
	_ resource.ResourceWithImportState = &nodeACLResource{}

	nodeACLLocks = &nodeACLLockMap{locks: map[string]*nodeACLLockEntry{}}
)

type NodeACLModel struct {
	ID   types.String `tfsdk:"id"`
	Path types.String `tfsdk:"path"`
	ACL  types.List   `tfsdk:"acl"`
}

func NewNodeACLResource() resource.Resource {
	return &nodeACLResource{}
}

func (r *nodeACLResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_acl"
}

func (r *nodeACLResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.client = req.ProviderData.(yt.Client)
}

func (r *nodeACLResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a subset of the @acl attribute of an existing YTsaurus node.\n\n" +
			"The resource merges configured ACEs into the existing ACL and owns only ACEs it actually created. " +
			"Refresh filters ownership to ACEs still present remotely. " +
			"Delete removes only recorded owned ACEs and preserves unrelated ACL entries.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "ObjectID in the YTsaurus cluster, can be found in object's @id attribute.",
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
			"acl": schema.ListNestedAttribute{
				Required:     true,
				NestedObject: ACLSchema,
				Description:  "A list of ACE records merged into the node's @acl attribute. More information: https://ytsaurus.tech/docs/en/user-guide/storage/access-control.",
			},
		},
	}
}

func (r *nodeACLResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan NodeACLModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	desiredACL, diags := ExpandACL(ctx, plan.ACL)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	unlock := lockNodeACL(plan.Path.ValueString())
	defer unlock()

	p := ypath.Path(plan.Path.ValueString())
	if ok := r.nodeExists(ctx, p, "creating node_acl", resp.Diagnostics.AddError); !ok {
		return
	}

	currentACL, err := r.readACL(ctx, p)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating node_acl",
			fmt.Sprintf(
				"Could not read ACL from node %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	state, diags := r.stateWithACL(ctx, p, plan.Path.ValueString(), desiredACL)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	mergedACL, createdACL := mergeACL(currentACL, desiredACL, nil)
	remoteChanged := false
	if !aclEqual(currentACL, mergedACL) {
		if ok := r.setACL(ctx, p, mergedACL, "creating node_acl", resp.Diagnostics.AddError); !ok {
			return
		}
		remoteChanged = true
	}

	resp.Diagnostics.Append(setCreatedACL(ctx, resp.Private, createdACL)...)
	if resp.Diagnostics.HasError() {
		if remoteChanged {
			r.rollbackACL(ctx, p, currentACL, "rolling back node_acl creation", resp.Diagnostics.AddError)
		}
		return
	}

	stateDiags := resp.State.Set(ctx, state)
	resp.Diagnostics.Append(stateDiags...)
	if stateDiags.HasError() && remoteChanged {
		r.rollbackACL(ctx, p, currentACL, "rolling back node_acl creation", resp.Diagnostics.AddError)
		return
	}
}

func (r *nodeACLResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state NodeACLModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := targetPath(state)
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading node_acl",
			fmt.Sprintf(
				"Could not check node %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}

	currentACL, err := r.readACL(ctx, p)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading node_acl",
			fmt.Sprintf(
				"Could not read node %q ACL, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	managedACL, diags := aclFromState(ctx, state.ACL, currentACL)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	createdACL, _, diags := getCreatedACL(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(setCreatedACL(ctx, resp.Private, filterExistingACL(createdACL, currentACL))...)
	if resp.Diagnostics.HasError() {
		return
	}

	newState, diags := r.stateWithACL(ctx, p, state.Path.ValueString(), managedACL)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, newState)...)
}

func (r *nodeACLResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan NodeACLModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state NodeACLModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !plan.Path.Equal(state.Path) {
		resp.Diagnostics.AddError(
			"Error updating node_acl",
			"Builtin attribute 'path' cannot be updated, please delete and recreate the node_acl resource.",
		)
		return
	}

	desiredACL, diags := ExpandACL(ctx, plan.ACL)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	createdACL, _, diags := getCreatedACL(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	unlock := lockNodeACL(state.Path.ValueString())
	defer unlock()

	p := targetPath(state)
	if ok := r.nodeExists(ctx, p, "updating node_acl", resp.Diagnostics.AddError); !ok {
		return
	}

	currentACL, err := r.readACL(ctx, p)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating node_acl",
			fmt.Sprintf(
				"Could not read ACL from node %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	newState, diags := r.stateWithACL(ctx, p, state.Path.ValueString(), desiredACL)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	mergedACL, nextCreatedACL := mergeACL(currentACL, desiredACL, createdACL)
	remoteChanged := false
	if !aclEqual(currentACL, mergedACL) {
		if ok := r.setACL(ctx, p, mergedACL, "updating node_acl", resp.Diagnostics.AddError); !ok {
			return
		}
		remoteChanged = true
	}

	resp.Diagnostics.Append(setCreatedACL(ctx, resp.Private, nextCreatedACL)...)
	if resp.Diagnostics.HasError() {
		if remoteChanged {
			r.rollbackACL(ctx, p, currentACL, "rolling back node_acl update", resp.Diagnostics.AddError)
		}
		return
	}

	stateDiags := resp.State.Set(ctx, newState)
	resp.Diagnostics.Append(stateDiags...)
	if stateDiags.HasError() && remoteChanged {
		r.rollbackACL(ctx, p, currentACL, "rolling back node_acl update", resp.Diagnostics.AddError)
		return
	}
}

func (r *nodeACLResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state NodeACLModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createdACL, ok, diags := getCreatedACL(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !ok {
		return
	}

	unlock := lockNodeACL(state.Path.ValueString())
	defer unlock()

	p := targetPath(state)
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting node_acl",
			fmt.Sprintf(
				"Could not check node %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}
	if !ok {
		return
	}

	currentACL, err := r.readACL(ctx, p)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting node_acl",
			fmt.Sprintf(
				"Could not read ACL from node %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	acl, changed := removeACL(currentACL, createdACL)
	if !changed {
		return
	}

	if err := r.client.SetNode(ctx, p.Attr(nodeACLAttributeName), acl, nil); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting node_acl",
			fmt.Sprintf(
				"Could not remove managed ACL from node %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}
}

func (r *nodeACLResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, tfpath.Root("path"), req.ID)...)
}

func (r *nodeACLResource) nodeExists(ctx context.Context, p ypath.Path, operation string, addError func(string, string)) bool {
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf(
				"Could not check node %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return false
	}
	if !ok {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf(
				"The node %q does not exist.",
				p.String(),
			),
		)
		return false
	}
	return true
}

func (r *nodeACLResource) setACL(ctx context.Context, p ypath.Path, ytACL []yt.ACE, operation string, addError func(string, string)) bool {
	if ytACL == nil {
		ytACL = []yt.ACE{}
	}

	if err := r.client.SetNode(ctx, p.Attr(nodeACLAttributeName), ytACL, nil); err != nil {
		addError(
			fmt.Sprintf("Error %s", operation),
			fmt.Sprintf(
				"Could not set node %q ACL, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return false
	}

	return true
}

func (r *nodeACLResource) rollbackACL(ctx context.Context, p ypath.Path, previousACL []yt.ACE, operation string, addError func(string, string)) {
	r.setACL(ctx, p, previousACL, operation, addError)
}

func (r *nodeACLResource) stateWithACL(ctx context.Context, p ypath.Path, nodePath string, ytACL []yt.ACE) (NodeACLModel, diag.Diagnostics) {
	var diags diag.Diagnostics

	var id string
	if err := r.client.GetNode(ctx, p.Attr("id"), &id, nil); err != nil {
		diags.AddError(
			"Error reading node_acl",
			fmt.Sprintf(
				"Could not read node %q id, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return NodeACLModel{}, diags
	}

	acl, valDiags := FlattenACL(ctx, ytACL)
	diags.Append(valDiags...)
	if diags.HasError() {
		return NodeACLModel{}, diags
	}

	return NodeACLModel{
		ID:   types.StringValue(id),
		Path: types.StringValue(nodePath),
		ACL:  acl,
	}, diags
}

func (r *nodeACLResource) readACL(ctx context.Context, p ypath.Path) ([]yt.ACE, error) {
	ytACL := []yt.ACE{}
	err := r.client.GetNode(ctx, p.Attr(nodeACLAttributeName), &ytACL, nil)
	return ytACL, err
}

func targetPath(m NodeACLModel) ypath.Path {
	if !m.ID.IsNull() && !m.ID.IsUnknown() && m.ID.ValueString() != "" {
		return ypath.Path(fmt.Sprintf("#%s", m.ID.ValueString()))
	}
	return ypath.Path(m.Path.ValueString())
}

func lockNodeACL(key string) func() {
	return nodeACLLocks.lock(key)
}

func (m *nodeACLLockMap) lock(key string) func() {
	m.mu.Lock()
	entry := m.locks[key]
	if entry == nil {
		entry = &nodeACLLockEntry{}
		m.locks[key] = entry
	}
	entry.refs++
	m.mu.Unlock()

	entry.mu.Lock()

	return func() {
		entry.mu.Unlock()

		m.mu.Lock()
		defer m.mu.Unlock()

		entry.refs--
		if entry.refs == 0 {
			delete(m.locks, key)
		}
	}
}

func aclFromState(ctx context.Context, aclList types.List, currentACL []yt.ACE) ([]yt.ACE, diag.Diagnostics) {
	if aclList.IsNull() || aclList.IsUnknown() {
		return currentACL, nil
	}

	stateACL, diags := ExpandACL(ctx, aclList)
	if diags.HasError() {
		return nil, diags
	}

	return filterExistingACL(stateACL, currentACL), diags
}

func mergeACL(currentACL, desiredACL, createdACL []yt.ACE) ([]yt.ACE, []yt.ACE) {
	result := cloneACL(currentACL)
	nextCreatedACL := make([]yt.ACE, 0, len(createdACL)+len(desiredACL))

	for _, ace := range createdACL {
		if !containsACE(desiredACL, ace) {
			var removed bool
			result, removed = removeACE(result, ace)
			if removed {
				continue
			}
		}

		if containsACE(desiredACL, ace) && containsACE(result, ace) && !containsACE(nextCreatedACL, ace) {
			nextCreatedACL = append(nextCreatedACL, ace)
		}
	}

	for _, ace := range desiredACL {
		if containsACE(result, ace) {
			continue
		}

		result = append(result, ace)
		if !containsACE(nextCreatedACL, ace) {
			nextCreatedACL = append(nextCreatedACL, ace)
		}
	}

	return result, nextCreatedACL
}

func removeACL(currentACL, aclToRemove []yt.ACE) ([]yt.ACE, bool) {
	result := cloneACL(currentACL)
	changed := false

	for _, ace := range aclToRemove {
		var removed bool
		result, removed = removeACE(result, ace)
		changed = changed || removed
	}

	return result, changed
}

func aclEqual(a, b []yt.ACE) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if !aceEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func filterExistingACL(acl, currentACL []yt.ACE) []yt.ACE {
	filtered := make([]yt.ACE, 0, len(acl))
	for _, ace := range acl {
		if containsACE(currentACL, ace) {
			filtered = append(filtered, ace)
		}
	}
	return filtered
}

func cloneACL(acl []yt.ACE) []yt.ACE {
	if acl == nil {
		return []yt.ACE{}
	}

	clone := make([]yt.ACE, len(acl))
	copy(clone, acl)
	return clone
}

func containsACE(acl []yt.ACE, ace yt.ACE) bool {
	for _, currentACE := range acl {
		if aceEqual(currentACE, ace) {
			return true
		}
	}
	return false
}

func removeACE(acl []yt.ACE, ace yt.ACE) ([]yt.ACE, bool) {
	for i, currentACE := range acl {
		if aceEqual(currentACE, ace) {
			return append(acl[:i], acl[i+1:]...), true
		}
	}
	return acl, false
}

func aceEqual(a, b yt.ACE) bool {
	if a.Action != b.Action ||
		a.InheritanceMode != b.InheritanceMode ||
		a.RowAccessPredicate != b.RowAccessPredicate ||
		a.SubjectTagFilter != b.SubjectTagFilter {
		return false
	}

	if !stringMultisetEqual(a.Subjects, b.Subjects) ||
		!stringMultisetEqual(a.Permissions, b.Permissions) ||
		!stringMultisetEqual(a.Columns, b.Columns) {
		return false
	}

	if (a.Vital == nil) != (b.Vital == nil) {
		return false
	}
	if a.Vital != nil && *a.Vital != *b.Vital {
		return false
	}

	return true
}

func stringMultisetEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	counts := make(map[string]int, len(a))
	for _, value := range a {
		counts[value]++
	}
	for _, value := range b {
		counts[value]--
		if counts[value] < 0 {
			return false
		}
	}
	return true
}

func setCreatedACL(ctx context.Context, private privateStateSetter, ytACL []yt.ACE) diag.Diagnostics {
	var diags diag.Diagnostics

	if ytACL == nil {
		ytACL = []yt.ACE{}
	}

	payload, err := json.Marshal(ytACL)
	if err != nil {
		diags.AddError(
			"Error saving created ACL",
			fmt.Sprintf("Could not encode created ACL, unexpected error: %q", err.Error()),
		)
		return diags
	}

	diags.Append(private.SetKey(ctx, nodeACLCreatedACLStateKey, payload)...)
	return diags
}

func getCreatedACL(ctx context.Context, private privateStateGetter) ([]yt.ACE, bool, diag.Diagnostics) {
	var diags diag.Diagnostics

	payload, valDiags := private.GetKey(ctx, nodeACLCreatedACLStateKey)
	diags.Append(valDiags...)
	if diags.HasError() || payload == nil {
		return nil, false, diags
	}

	var ytACL []yt.ACE
	if err := json.Unmarshal(payload, &ytACL); err != nil {
		diags.AddError(
			"Error reading created ACL",
			fmt.Sprintf("Could not decode created ACL, unexpected error: %q", err.Error()),
		)
		return nil, false, diags
	}

	if ytACL == nil {
		ytACL = []yt.ACE{}
	}

	return ytACL, true, diags
}
