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

type accessControlObjectResource struct {
	client yt.Client
}

type AccessControlObjectModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Namespace    types.String `tfsdk:"namespace"`
	PrincipalACL types.List   `tfsdk:"principal_acl"`
	ACL          types.List   `tfsdk:"acl"`
	InheritACL   types.Bool   `tfsdk:"inherit_acl"`
}

var (
	_ resource.Resource                = &accessControlObjectResource{}
	_ resource.ResourceWithConfigure   = &accessControlObjectResource{}
	_ resource.ResourceWithImportState = &accessControlObjectResource{}
)

func NewAccessControlObjectResource() resource.Resource {
	return &accessControlObjectResource{}
}

func (r *accessControlObjectResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_control_object"
}

func (r *accessControlObjectResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	r.client = req.ProviderData.(yt.Client)
}

func (r *accessControlObjectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a YTsaurus access control object (ACO) under `//sys/access_control_object_namespaces/<namespace>/<name>`.\n\n" +
			"Access control objects govern permissions for entities such as Query Tracker queries (`namespace = \"queries\"`) or CHYT cliques (`namespace = \"chyt\"`). " +
			"Permissions on the bound entities are stored in `principal_acl` (`@principal_acl`), while `acl` (`@acl`) governs access to the ACO itself.\n\n" +
			"Changing `name` or `namespace` replaces the resource. When `principal_acl` or `acl` is omitted or `null`, the corresponding remote attribute is left unmanaged; set it to `[]` to explicitly clear all ACEs.\n\n" +
			"More information:\n" +
			"https://ytsaurus.tech/docs/en/user-guide/query-tracker/about#access-control",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "ObjectID in the YTsaurus cluster, can be found in an object's @id attribute. Import accepts namespace/name or an object ID prefixed with #; values without # are always treated as namespace/name.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Access control object name, unique within the namespace.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"namespace": schema.StringAttribute{
				Required:    true,
				Description: "Access control object namespace name (for example, queries or chyt).",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"principal_acl": schema.ListNestedAttribute{
				Optional:     true,
				NestedObject: acl.ACLSchema,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
				Description: "A list of ACE records stored in @principal_acl, governing access to entities bound to this access control object (such as Query Tracker queries or CHYT cliques). When omitted or null, @principal_acl is left unmanaged. Set to [] to clear all ACEs. More information: https://ytsaurus.tech/docs/en/user-guide/query-tracker/about#access-control.",
			},
			"acl": schema.ListNestedAttribute{
				Optional:     true,
				NestedObject: acl.ACLSchema,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
				Description: "A list of ACE records stored in @acl, governing access to the access control object itself. When omitted or null, @acl is left unmanaged. Set to [] to clear all ACEs. More information: https://ytsaurus.tech/docs/en/user-guide/storage/access-control.",
			},
			"inherit_acl": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
				Description: "Enable or disable ACL inheritance for the access control object's own @acl from its namespace.",
			},
		},
	}
}

func (r *accessControlObjectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan AccessControlObjectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createOptions := &yt.CreateObjectOptions{
		Attributes: map[string]interface{}{
			"name":               plan.Name.ValueString(),
			"namespace":          plan.Namespace.ValueString(),
			"terraform_resource": true,
		},
	}

	if !plan.PrincipalACL.IsNull() {
		ytPrincipalACL, diags := acl.ExpandACL(ctx, plan.PrincipalACL)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		createOptions.Attributes["principal_acl"] = ytPrincipalACL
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

	id, err := r.client.CreateObject(ctx, yt.NodeAccessControlObject, createOptions)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating access_control_object",
			fmt.Sprintf(
				"Could not create access control object %q in namespace %q, unexpected error: %q",
				plan.Name.ValueString(),
				plan.Namespace.ValueString(),
				err.Error(),
			),
		)
		return
	}

	plan.ID = types.StringValue(id.String())
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *accessControlObjectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var prior AccessControlObjectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	objectID := prior.ID.ValueString()
	exists, err := ytsaurus.ObjectExistsByID(ctx, r.client, objectID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading access_control_object",
			fmt.Sprintf(
				"Could not check access control object by id %q, unexpected error: %q",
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

	var ytACO ytsaurus.AccessControlObject
	if err := ytsaurus.GetObjectByID(ctx, r.client, objectID, &ytACO); err != nil {
		resp.Diagnostics.AddError(
			"Error reading access_control_object",
			fmt.Sprintf(
				"Could not read access control object by id %q, unexpected error: %q",
				objectID,
				err.Error(),
			),
		)
		return
	}

	importing := prior.Name.IsNull()
	principalACL, diags := flattenOptionalACL(ctx, ytACO.PrincipalACL, prior.PrincipalACL, importing)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	aclList, diags := flattenOptionalACL(ctx, ytACO.ACL, prior.ACL, importing)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	state := AccessControlObjectModel{
		ID:           types.StringValue(ytACO.ID),
		Name:         types.StringValue(ytACO.Name),
		Namespace:    types.StringValue(ytACO.Namespace),
		PrincipalACL: principalACL,
		ACL:          aclList,
		InheritACL:   inheritACLValue(ytACO.InheritACL),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *accessControlObjectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan AccessControlObjectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state AccessControlObjectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !plan.Name.Equal(state.Name) || !plan.Namespace.Equal(state.Namespace) {
		resp.Diagnostics.AddError(
			"Error updating access_control_object",
			"Attributes 'name' and 'namespace' cannot be updated in place; recreate the access control object instead.",
		)
		return
	}

	p := ypath.Path(fmt.Sprintf("#%s", state.ID.ValueString()))

	if !plan.PrincipalACL.IsNull() && !plan.PrincipalACL.Equal(state.PrincipalACL) {
		ytPrincipalACL, diags := acl.ExpandACL(ctx, plan.PrincipalACL)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if err := r.client.SetNode(ctx, p.Attr("principal_acl"), ytPrincipalACL, nil); err != nil {
			resp.Diagnostics.AddError(
				"Error updating access_control_object",
				fmt.Sprintf(
					"Could not set %q, unexpected error: %q",
					p.Attr("principal_acl").String(),
					err.Error(),
				),
			)
			return
		}
	}

	if !plan.ACL.IsNull() && !plan.ACL.Equal(state.ACL) {
		ytACL, diags := acl.ExpandACL(ctx, plan.ACL)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if err := r.client.SetNode(ctx, p.Attr("acl"), ytACL, nil); err != nil {
			resp.Diagnostics.AddError(
				"Error updating access_control_object",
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
				"Error updating access_control_object",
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

func (r *accessControlObjectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state AccessControlObjectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	objectID := state.ID.ValueString()
	exists, err := ytsaurus.ObjectExistsByID(ctx, r.client, objectID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting access_control_object",
			fmt.Sprintf(
				"Could not check access control object by id %q, unexpected error: %q",
				objectID,
				err.Error(),
			),
		)
		return
	}
	if !exists {
		return
	}

	p := objectPath(state.Namespace.ValueString(), state.Name.ValueString())
	// Every access_control_object contains a virtual "principal" child node,
	// so YTsaurus requires recursive=true to remove it.
	if err := r.client.RemoveNode(ctx, p, &yt.RemoveNodeOptions{Recursive: true}); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting access_control_object",
			fmt.Sprintf(
				"Could not delete access control object %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	if err := waitUntilObjectDeleted(ctx, r.client, objectID); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting access_control_object",
			fmt.Sprintf(
				"Timed out waiting for access control object %q (%q) deletion: %q",
				p.String(),
				objectID,
				err.Error(),
			),
		)
		return
	}
}

func (r *accessControlObjectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	objectID, err := objectIDFromImportID(ctx, r.client, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing access_control_object", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), objectID)...)
}
