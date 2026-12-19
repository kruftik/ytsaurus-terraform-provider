package cypressnode

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

type Client interface {
	NodeExists(ctx context.Context, path ypath.YPath, options *yt.NodeExistsOptions) (bool, error)
	GetNode(ctx context.Context, path ypath.YPath, result any, options *yt.GetNodeOptions) error
	SetNode(ctx context.Context, path ypath.YPath, value any, options *yt.SetNodeOptions) error
	RemoveNode(ctx context.Context, path ypath.YPath, options *yt.RemoveNodeOptions) error
	CreateNode(ctx context.Context, path ypath.YPath, nodeType yt.NodeType, options *yt.CreateNodeOptions) (yt.NodeID, error)
}

type Model struct {
	ID      types.String `tfsdk:"id"`
	Path    types.String `tfsdk:"path"`
	Account types.String `tfsdk:"account"`
	ACL     types.List   `tfsdk:"acl"`
}

func Schema(extraAttributes map[string]schema.Attribute) schema.Schema {
	attributes := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:    true,
			Description: "ObjectID in the YTsaurus cluster, can be found in object's @id attribute. Import accepts either this ID or the node absolute path.",
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		},
		"path": schema.StringAttribute{
			Required:    true,
			Description: "Node absolute path.",
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
		},
		"account": schema.StringAttribute{
			Optional: true,
			Computed: true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
			Description: "Account used to keep track of the resources being used by a specific node.",
		},
		"acl": schema.ListNestedAttribute{
			Optional:     true,
			NestedObject: acl.ACLSchema,
			PlanModifiers: []planmodifier.List{
				listplanmodifier.UseStateForUnknown(),
			},
			Description: "A list of ACE records. More information: https://ytsaurus.tech/docs/en/user-guide/storage/access-control.",
		},
	}

	for name, attribute := range extraAttributes {
		attributes[name] = attribute
	}

	return schema.Schema{
		Attributes: attributes,
	}
}

func flattenNodeACL(ctx context.Context, remote []yt.ACE, reference types.List) (types.List, diag.Diagnostics) {
	if reference.IsNull() {
		return acl.FlattenACL(ctx, nil)
	}
	if len(remote) == 0 {
		elemType := reference.ElementType(ctx)
		if elemType == nil {
			nullList, diags := acl.FlattenACL(ctx, nil)
			if diags.HasError() {
				return nullList, diags
			}
			elemType = nullList.ElementType(ctx)
		}
		return types.ListValue(elemType, []attr.Value{})
	}
	return acl.FlattenACL(ctx, remote)
}

func ToModel(ctx context.Context, node ytsaurus.CypressNode, referenceACL types.List) (Model, diag.Diagnostics) {
	aclList, diags := flattenNodeACL(ctx, node.ACL, referenceACL)
	return Model{
		ID:      types.StringValue(node.ID),
		Path:    types.StringValue(node.Path),
		Account: types.StringValue(node.Account),
		ACL:     aclList,
	}, diags
}

func ToYTsaurusNode(ctx context.Context, model Model) (ytsaurus.CypressNode, diag.Diagnostics) {
	aclValue, diags := acl.ExpandACL(ctx, model.ACL)
	return ytsaurus.CypressNode{
		Path:    model.Path.ValueString(),
		Account: model.Account.ValueString(),
		ACL:     aclValue,
	}, diags
}

func Create(ctx context.Context, client Client, resourceName string, nodeType yt.NodeType, plan Model, extraAttributes map[string]interface{}) (Model, diag.Diagnostics) {
	var diags diag.Diagnostics

	ytNode, nodeDiags := ToYTsaurusNode(ctx, plan)
	diags.Append(nodeDiags...)
	if diags.HasError() {
		return Model{}, diags
	}

	createOptions := &yt.CreateNodeOptions{
		Attributes: map[string]interface{}{
			"terraform_resource": true,
		},
	}
	for key, value := range extraAttributes {
		createOptions.Attributes[key] = value
	}
	if !plan.ACL.IsNull() {
		createOptions.Attributes["acl"] = ytNode.ACL
	}
	if !plan.Account.IsNull() && !plan.Account.IsUnknown() && ytNode.Account != "" {
		createOptions.Attributes["account"] = ytNode.Account
	}

	p := ypath.Path(ytNode.Path)
	id, err := client.CreateNode(ctx, p, nodeType, createOptions)
	if err != nil {
		diags.AddError(
			fmt.Sprintf("Error creating %s", resourceName),
			fmt.Sprintf("Could not create %s %q, unexpected error: %q", resourceName, p.String(), err.Error()),
		)
		return Model{}, diags
	}
	ytNode.ID = id.String()

	if ytNode.Account == "" {
		if err := client.GetNode(ctx, p.Attr("account"), &ytNode.Account, nil); err != nil {
			diags.AddError(
				fmt.Sprintf("Error creating %s", resourceName),
				fmt.Sprintf("Could not read 'account' attribute, unexpected error: %q", err.Error()),
			)
			diags.Append(removeCreatedNode(ctx, client, resourceName, ytNode.ID)...)
			return Model{}, diags
		}
	}

	model, modelDiags := ToModel(ctx, ytNode, plan.ACL)
	diags.Append(modelDiags...)
	return model, diags
}

func Read(ctx context.Context, client Client, resourceName string, prior Model) (Model, bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	objectID := prior.ID.ValueString()
	node := ytsaurus.CypressNode{ID: objectID}

	exists, err := ytsaurus.ObjectExistsByID(ctx, client, objectID)
	if err != nil {
		diags.AddError(
			fmt.Sprintf("Error reading %s", resourceName),
			fmt.Sprintf("Could not check %s with id %q, unexpected error: %q", resourceName, objectID, err.Error()),
		)
		return Model{}, false, diags
	}
	if !exists {
		return Model{}, false, diags
	}

	p := ypath.Path(fmt.Sprintf("#%s", objectID))
	if err := client.GetNode(ctx, p.Attr("path"), &node.Path, nil); err != nil {
		diags.AddError(
			fmt.Sprintf("Error reading %s @path attribute", resourceName),
			fmt.Sprintf("Could not read %s %q, unexpected error: %q", resourceName, p.Attr("path").String(), err.Error()),
		)
		return Model{}, true, diags
	}
	if err := client.GetNode(ctx, p.Attr("account"), &node.Account, nil); err != nil {
		diags.AddError(
			fmt.Sprintf("Error reading %s @account attribute", resourceName),
			fmt.Sprintf("Could not read %s %q, unexpected error: %q", resourceName, p.Attr("account").String(), err.Error()),
		)
		return Model{}, true, diags
	}
	if !prior.ACL.IsNull() {
		if err := client.GetNode(ctx, p.Attr("acl"), &node.ACL, nil); err != nil {
			diags.AddError(
				fmt.Sprintf("Error reading %s @acl attribute", resourceName),
				fmt.Sprintf("Could not read %s %q, unexpected error: %q", resourceName, p.Attr("acl").String(), err.Error()),
			)
			return Model{}, true, diags
		}
	}

	model, modelDiags := ToModel(ctx, node, prior.ACL)
	diags.Append(modelDiags...)
	return model, true, diags
}

func Update(ctx context.Context, client Client, resourceName string, state Model, plan Model, extraAttributes map[string]interface{}) diag.Diagnostics {
	var diags diag.Diagnostics

	if !plan.Path.Equal(state.Path) {
		diags.AddError(
			fmt.Sprintf("Error updating %s attributes", resourceName),
			"Builtin attribute 'path' cannot be updated",
		)
		return diags
	}

	ytNode, nodeDiags := ToYTsaurusNode(ctx, plan)
	diags.Append(nodeDiags...)
	if diags.HasError() {
		return diags
	}

	p := ypath.Path(fmt.Sprintf("#%s", state.ID.ValueString()))
	attributeUpdates := map[string]interface{}{}
	if !plan.Account.IsNull() && !plan.Account.Equal(state.Account) {
		attributeUpdates["account"] = ytNode.Account
	}
	if !plan.ACL.IsNull() && !plan.ACL.Equal(state.ACL) {
		attributeUpdates["acl"] = ytNode.ACL
	}
	for key, value := range extraAttributes {
		attributeUpdates[key] = value
	}
	for key, value := range attributeUpdates {
		if err := client.SetNode(ctx, p.Attr(key), value, nil); err != nil {
			diags.AddError(
				fmt.Sprintf("Error updating %s attributes", resourceName),
				fmt.Sprintf("Could not set node %q to '%v', unexpected error: %q", p.Attr(key).String(), value, err.Error()),
			)
			return diags
		}
	}

	return diags
}

func Delete(ctx context.Context, client Client, resourceName string, objectID string) diag.Diagnostics {
	var diags diag.Diagnostics

	p := objectIDPath(objectID)
	if err := client.RemoveNode(ctx, p, nil); err != nil {
		diags.AddError(
			fmt.Sprintf("Error deleting %s", resourceName),
			fmt.Sprintf("Could not delete %s %q, unexpected error: %q", resourceName, p.String(), err.Error()),
		)
		return diags
	}

	return diags
}

func removeCreatedNode(ctx context.Context, client Client, resourceName string, objectID string) diag.Diagnostics {
	var diags diag.Diagnostics

	p := objectIDPath(objectID)
	if err := client.RemoveNode(ctx, p, nil); err != nil {
		diags.AddError(
			fmt.Sprintf("Error cleaning up %s", resourceName),
			fmt.Sprintf("Could not delete newly-created %s %q after create failed, unexpected error: %q", resourceName, p.String(), err.Error()),
		)
	}

	return diags
}

func objectIDPath(objectID string) ypath.Path {
	return ypath.Path(fmt.Sprintf("#%s", strings.TrimPrefix(objectID, "#")))
}

func ImportState(ctx context.Context, client Client, resourceName string, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	objectID, err := ytsaurus.CypressNodeIDFromImportID(ctx, client, req.ID, false)
	if err != nil {
		resp.Diagnostics.AddError(
			fmt.Sprintf("Error importing %s", resourceName),
			fmt.Sprintf("Could not resolve import ID %q to a Cypress node ID, unexpected error: %q", req.ID, err.Error()),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), objectID)...)
}
