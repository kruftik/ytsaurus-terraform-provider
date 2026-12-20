package accesscontrolobject

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

type accessControlObjectNamespaceResource struct {
	client yt.Client
}

type AccessControlObjectNamespaceModel struct {
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	ACL        types.List   `tfsdk:"acl"`
	InheritACL types.Bool   `tfsdk:"inherit_acl"`
}

var (
	_ resource.Resource                = &accessControlObjectNamespaceResource{}
	_ resource.ResourceWithConfigure   = &accessControlObjectNamespaceResource{}
	_ resource.ResourceWithImportState = &accessControlObjectNamespaceResource{}
)

func NewAccessControlObjectNamespaceResource() resource.Resource {
	return &accessControlObjectNamespaceResource{}
}

func (r *accessControlObjectNamespaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_control_object_namespace"
}

func (r *accessControlObjectNamespaceResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	r.client = req.ProviderData.(yt.Client)
}

func (r *accessControlObjectNamespaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a YTsaurus access control object namespace under `//sys/access_control_object_namespaces/<name>` (for example, `queries` for Query Tracker or `chyt` for CHYT cliques).\n\n" +
			"Changing `name` replaces the resource. When `acl` is omitted or `null`, the namespace's `@acl` attribute is left unmanaged; set `acl = []` to explicitly clear all ACEs.\n\n" +
			"More information:\n" +
			"https://ytsaurus.tech/docs/en/user-guide/query-tracker/about#access-control",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "ObjectID in the YTsaurus cluster, can be found in an object's @id attribute. Import accepts a namespace name or an object ID prefixed with #; values without # are always treated as names.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Access control object namespace name (for example, queries or chyt).",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"acl": schema.ListNestedAttribute{
				Optional:     true,
				NestedObject: acl.ACLSchema,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
				Description: "A list of ACE records governing access to the namespace itself. When omitted or null, @acl is left unmanaged. Set to [] to clear all ACEs. More information: https://ytsaurus.tech/docs/en/user-guide/storage/access-control.",
			},
			"inherit_acl": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
				Description: "Enable or disable ACL inheritance from an object's parents.",
			},
		},
	}
}

func (r *accessControlObjectNamespaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan AccessControlObjectNamespaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createOptions := &yt.CreateObjectOptions{
		Attributes: map[string]interface{}{
			"name":               plan.Name.ValueString(),
			"terraform_resource": true,
		},
	}

	if !plan.ACL.IsNull() {
		ytACL, diags := acl.ExpandACL(ctx, plan.ACL)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		createOptions.Attributes["acl"] = ytACL
	}
	if !plan.InheritACL.ValueBool() {
		createOptions.Attributes["inherit_acl"] = false
	}

	id, err := r.client.CreateObject(ctx, yt.NodeAccessControlObjectNamespace, createOptions)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating access_control_object_namespace",
			fmt.Sprintf(
				"Could not create access control object namespace %q, unexpected error: %q",
				plan.Name.ValueString(),
				err.Error(),
			),
		)
		return
	}

	plan.ID = types.StringValue(id.String())
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *accessControlObjectNamespaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var prior AccessControlObjectNamespaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	objectID := prior.ID.ValueString()
	exists, err := ytsaurus.ObjectExistsByID(ctx, r.client, objectID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading access_control_object_namespace",
			fmt.Sprintf(
				"Could not check access control object namespace by id %q, unexpected error: %q",
				objectID,
				err.Error(),
			),
		)
		return
	}
	if !exists {
		resp.State.RemoveResource(ctx)
		return
	}

	var ytNS ytsaurus.AccessControlObjectNamespace
	if err := ytsaurus.GetObjectByID(ctx, r.client, objectID, &ytNS); err != nil {
		resp.Diagnostics.AddError(
			"Error reading access_control_object_namespace",
			fmt.Sprintf(
				"Could not read access control object namespace by id %q, unexpected error: %q",
				objectID,
				err.Error(),
			),
		)
		return
	}

	importing := prior.Name.IsNull()
	aclList, diags := flattenOptionalACL(ctx, ytNS.ACL, prior.ACL, importing)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	state := AccessControlObjectNamespaceModel{
		ID:         types.StringValue(ytNS.ID),
		Name:       types.StringValue(ytNS.Name),
		ACL:        aclList,
		InheritACL: inheritACLValue(ytNS.InheritACL),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *accessControlObjectNamespaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan AccessControlObjectNamespaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state AccessControlObjectNamespaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !plan.Name.Equal(state.Name) {
		resp.Diagnostics.AddError(
			"Error updating access_control_object_namespace",
			"Attribute 'name' cannot be updated in place; recreate the namespace instead.",
		)
		return
	}

	p := ypath.Path(fmt.Sprintf("#%s", state.ID.ValueString()))

	if !plan.ACL.IsNull() && !plan.ACL.Equal(state.ACL) {
		ytACL, diags := acl.ExpandACL(ctx, plan.ACL)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if err := r.client.SetNode(ctx, p.Attr("acl"), ytACL, nil); err != nil {
			resp.Diagnostics.AddError(
				"Error updating access_control_object_namespace",
				fmt.Sprintf(
					"Could not set %q, unexpected error: %q",
					p.Attr("acl").String(),
					err.Error(),
				),
			)
			return
		}
	}

	if !plan.InheritACL.Equal(state.InheritACL) {
		if err := r.client.SetNode(ctx, p.Attr("inherit_acl"), plan.InheritACL.ValueBool(), nil); err != nil {
			resp.Diagnostics.AddError(
				"Error updating access_control_object_namespace",
				fmt.Sprintf(
					"Could not set %q, unexpected error: %q",
					p.Attr("inherit_acl").String(),
					err.Error(),
				),
			)
			return
		}
	}

	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *accessControlObjectNamespaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state AccessControlObjectNamespaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	objectID := state.ID.ValueString()
	exists, err := ytsaurus.ObjectExistsByID(ctx, r.client, objectID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting access_control_object_namespace",
			fmt.Sprintf(
				"Could not check access control object namespace by id %q, unexpected error: %q",
				objectID,
				err.Error(),
			),
		)
		return
	}
	if !exists {
		return
	}

	p := namespacePath(state.Name.ValueString())
	// YTsaurus requires recursive=true to remove an access_control_object_namespace;
	// non-recursive removal is a no-op on empty namespaces.
	if err := r.client.RemoveNode(ctx, p, &yt.RemoveNodeOptions{Recursive: true}); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting access_control_object_namespace",
			fmt.Sprintf(
				"Could not delete access control object namespace %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	if err := waitUntilObjectDeleted(ctx, r.client, objectID); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting access_control_object_namespace",
			fmt.Sprintf(
				"Timed out waiting for access control object namespace %q (%q) deletion: %q",
				p.String(),
				objectID,
				err.Error(),
			),
		)
		return
	}
}

func (r *accessControlObjectNamespaceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	objectID, err := ytsaurus.NamedObjectIDFromImportID(ctx, r.client, accessControlObjectNamespacesRoot, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing access_control_object_namespace", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), objectID)...)
}
