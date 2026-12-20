package acl

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/yt"
)

const (
	InheritanceModeObjectAndDescendants     string = "object_and_descendants"
	InheritanceModeObjectOnly               string = "object_only"
	InheritanceModeDescendantsOnly          string = "descendants_only"
	InheritanceModeImmediateDescendantsOnly string = "immediate_descendants_only"
)

type ACEModel struct {
	Action          types.String `tfsdk:"action"`
	Subjects        types.Set    `tfsdk:"subjects"`
	Permissions     types.Set    `tfsdk:"permissions"`
	InheritanceMode types.String `tfsdk:"inheritance_mode"`
	Vital           types.Bool   `tfsdk:"vital"`
}

func boolPointerFromTF(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueBoolPointer()
}

func toYTsaurusACE(ace ACEModel) (yt.ACE, diag.Diagnostics) {
	ytACE := yt.ACE{}
	var diags diag.Diagnostics

	ytACE.Action = yt.SecurityAction(ace.Action.ValueString())
	ytACE.InheritanceMode = ace.InheritanceMode.ValueString()
	ytACE.Vital = boolPointerFromTF(ace.Vital)

	if !ace.Subjects.IsUnknown() {
		ytACE.Subjects = make([]string, 0, len(ace.Subjects.Elements()))
		diags.Append(ace.Subjects.ElementsAs(context.TODO(), &ytACE.Subjects, false)...)
	}

	if !ace.Permissions.IsUnknown() {
		permissions := make([]string, 0, len(ace.Permissions.Elements()))
		diags.Append(ace.Permissions.ElementsAs(context.TODO(), &permissions, false)...)
		for _, p := range permissions {
			ytACE.Permissions = append(ytACE.Permissions, yt.Permission(p))
		}
	}

	return ytACE, diags
}

func toACEModel(ytACE yt.ACE) (ACEModel, diag.Diagnostics) {
	ace := ACEModel{}
	var diags diag.Diagnostics

	ace.Action = types.StringValue(string(ytACE.Action))
	ace.InheritanceMode = types.StringValue(ytACE.InheritanceMode)
	ace.Vital = types.BoolPointerValue(ytACE.Vital)

	ace.Subjects, diags = types.SetValueFrom(context.TODO(), types.StringType, ytACE.Subjects)

	permissions := make([]string, 0, len(ytACE.Permissions))
	for _, p := range ytACE.Permissions {
		permissions = append(permissions, string(p))
	}
	var valDiags diag.Diagnostics
	ace.Permissions, valDiags = types.SetValueFrom(context.TODO(), types.StringType, permissions)
	diags.Append(valDiags...)

	return ace, diags
}

// flattenACE performs YT to Terraform conversion for ACE (Access Control Entry).
// Direction: YT -> Terraform
func flattenACE(ace yt.ACE) (ACEModel, diag.Diagnostics) {
	var diags diag.Diagnostics

	subjects := make([]string, 0, len(ace.Subjects))
	for _, s := range ace.Subjects {
		subjects = append(subjects, string(s))
	}
	subjectsSet, diags := types.SetValueFrom(context.TODO(), types.StringType, ace.Subjects)
	if diags.HasError() {
		return ACEModel{}, diags
	}

	permissions := make([]string, 0, len(ace.Permissions))
	for _, p := range ace.Permissions {
		permissions = append(permissions, string(p))
	}
	permissionsSet, diags := types.SetValueFrom(context.TODO(), types.StringType, permissions)
	if diags.HasError() {
		return ACEModel{}, diags
	}

	aceModel := ACEModel{
		Action:          types.StringValue(string(ace.Action)),
		InheritanceMode: types.StringValue(ace.InheritanceMode),
		Subjects:        subjectsSet,
		Permissions:     permissionsSet,
		Vital:           types.BoolPointerValue(ace.Vital),
	}

	return aceModel, diags
}

type ACLModel []ACEModel

var ACEAttrTypes = map[string]attr.Type{
	"action":           types.StringType,
	"subjects":         types.SetType{ElemType: types.StringType},
	"permissions":      types.SetType{ElemType: types.StringType},
	"inheritance_mode": types.StringType,
	"vital":            types.BoolType,
}

// FlattenACL performs YT to Terraform conversion for ACL resources.
// Direction: YT -> Terraform
func FlattenACL(ctx context.Context, acl []yt.ACE) (types.List, diag.Diagnostics) {
	var diags diag.Diagnostics

	var aclModel []ACEModel
	for _, ace := range acl {
		aceModel, diags := flattenACE(ace)
		if diags.HasError() {
			return types.ListNull(types.ObjectType{AttrTypes: ACEAttrTypes}), diags
		}
		aclModel = append(aclModel, aceModel)
	}

	aclList, diags := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: ACEAttrTypes}, aclModel)
	return aclList, diags
}

// ExpandACL performs Terraform to YT conversion for ACL.
// Direction: Terraform -> YT
func ExpandACL(ctx context.Context, aclList types.List) ([]yt.ACE, diag.Diagnostics) {
	var diags diag.Diagnostics
	if aclList.IsNull() {
		return nil, diags
	}

	if len(aclList.Elements()) == 0 {
		return []yt.ACE{}, diags
	}

	var aclModel ACLModel
	diags = aclList.ElementsAs(ctx, &aclModel, false)
	if diags.HasError() {
		return nil, diags
	}

	acl := make([]yt.ACE, 0, len(aclModel))
	for _, aceModel := range aclModel {

		subjects := []string{}
		if !aceModel.Subjects.IsNull() {
			subjects = make([]string, 0, len(aceModel.Subjects.Elements()))
			if diags := aceModel.Subjects.ElementsAs(ctx, &subjects, false); diags.HasError() {
				return nil, diags
			}
		}

		permissions := []string{}
		if !aceModel.Permissions.IsNull() {
			permissions = make([]string, 0, len(aceModel.Permissions.Elements()))
			if diags := aceModel.Permissions.ElementsAs(ctx, &permissions, false); diags.HasError() {
				return nil, diags
			}
		}

		acl = append(acl, yt.ACE{
			Action:          yt.SecurityAction(aceModel.Action.ValueString()),
			Subjects:        subjects,
			Permissions:     permissions,
			InheritanceMode: aceModel.InheritanceMode.ValueString(),
			Vital:           boolPointerFromTF(aceModel.Vital),
		})
	}

	return acl, diags
}

func ToYTsaurusACL(acl ACLModel) ([]yt.ACE, diag.Diagnostics) {
	var ytACL []yt.ACE
	var diags diag.Diagnostics

	if acl != nil {
		ytACL = make([]yt.ACE, 0, len(acl))
	}
	for _, ace := range acl {
		ytACE, aceDiags := toYTsaurusACE(ace)
		ytACL = append(ytACL, ytACE)
		diags.Append(aceDiags...)
	}

	return ytACL, diags
}

func ToACLModel(ytACL []yt.ACE) ACLModel {
	var acl ACLModel
	var diags diag.Diagnostics

	for _, ytACE := range ytACL {
		ace, aceDiags := toACEModel(ytACE)
		acl = append(acl, ace)
		diags.Append(aceDiags...)
	}

	return acl
}

type aceVitalValidator struct{}

func (v aceVitalValidator) Description(_ context.Context) string {
	return `validates that "register_queue_consumer" is the sole permission when present and that "vital" is set if and only if "permissions" is ["register_queue_consumer"]`
}

func (v aceVitalValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v aceVitalValidator) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	attrs := req.ConfigValue.Attributes()

	permissionsSet, ok := attrs["permissions"].(types.Set)
	if !ok || permissionsSet.IsNull() || permissionsSet.IsUnknown() {
		return
	}
	vitalBool, ok := attrs["vital"].(types.Bool)
	if !ok {
		return
	}

	hasRegisterQueueConsumer := false
	hasOtherKnownPermission := false
	hasUnknownPermission := false
	for _, elem := range permissionsSet.Elements() {
		s, ok := elem.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			hasUnknownPermission = true
			continue
		}
		if s.ValueString() == string(yt.PermissionRegisterQueueConsumer) {
			hasRegisterQueueConsumer = true
		} else {
			hasOtherKnownPermission = true
		}
	}

	if hasRegisterQueueConsumer && hasOtherKnownPermission {
		resp.Diagnostics.AddAttributeError(
			req.Path.AtName("permissions"),
			"Invalid ACE permissions",
			`Permission "register_queue_consumer" cannot be combined with other permissions in the same ACE.`,
		)
	}

	if hasRegisterQueueConsumer && vitalBool.IsNull() {
		resp.Diagnostics.AddAttributeError(
			req.Path.AtName("vital"),
			"Missing required vital attribute",
			`Attribute "vital" must be specified (true or false) when permissions contains "register_queue_consumer".`,
		)
	}

	if !vitalBool.IsNull() && !vitalBool.IsUnknown() && !hasRegisterQueueConsumer && (!hasUnknownPermission || hasOtherKnownPermission) {
		resp.Diagnostics.AddAttributeError(
			req.Path.AtName("vital"),
			"Invalid vital attribute",
			`Attribute "vital" can only be specified when permissions is ["register_queue_consumer"].`,
		)
	}
}

var ACLSchema = schema.NestedAttributeObject{
	Validators: []validator.Object{
		aceVitalValidator{},
	},
	Attributes: map[string]schema.Attribute{
		"action": schema.StringAttribute{
			Required: true,
			Validators: []validator.String{
				stringvalidator.OneOf(
					string(yt.ActionAllow),
					string(yt.ActionDeny),
				),
			},
			Description: "Either allow (allowing entry) or deny (denying entry).",
		},
		"subjects": schema.SetAttribute{
			Required:    true,
			ElementType: types.StringType,
			Description: "A list of names of subjects (users or groups) to which the entry applies.",
		},
		"permissions": schema.SetAttribute{
			Required:    true,
			ElementType: types.StringType,
			Validators: []validator.Set{
				setvalidator.ValueStringsAre(
					stringvalidator.OneOf(
						string(yt.PermissionRead),
						string(yt.PermissionWrite),
						string(yt.PermissionUse),
						string(yt.PermissionAdminister),
						string(yt.PermissionCreate),
						string(yt.PermissionRemove),
						string(yt.PermissionMount),
						string(yt.PermissionManage),
						string(yt.PermissionModifyChildren),
						string(yt.PermissionRegisterQueueConsumer),
					),
				),
			},
			Description: `A list of access types also called permissions.
Supported permissions:
  - read - Means reading a value or getting information about an object or its attributes
  - write - Means changing an object's state or its attributes
  - use - Applies to accounts, pools, and bundles and means usage (that is, the ability to insert new objects into the quota of a given account, run operations in a pool, or move a dynamic table to a bundle)
  - administer - Means changing the object access descriptor
  - create - Applies only to schemas and means creating objects of this type
  - remove - Means removing an object
  - mount - Means mounting, unmounting, remounting, and resharding a dynamic table
  - manage - Applies only to operations (not to Cypress nodes) and means managing that operation or its jobs
  - modify_children - Means changing a node's children
  - register_queue_consumer - Means registering a queue consumer (must be the only permission in the ACE and requires the vital attribute)
`,
		},
		"inheritance_mode": schema.StringAttribute{
			Optional: true,
			Computed: true,
			Default:  stringdefault.StaticString(InheritanceModeObjectAndDescendants),
			Validators: []validator.String{
				stringvalidator.OneOf(
					InheritanceModeObjectAndDescendants,
					InheritanceModeObjectOnly,
					InheritanceModeImmediateDescendantsOnly,
					InheritanceModeDescendantsOnly,
				),
			},
			Description: `The inheritance mode of this ACE, by default.
Can be:
  - object_only - The object_only value means that this entry affects only the object itself
  - object_and_descendants - The object_and_descendants value means that this entry affects the object and all its descendants, including indirect ones
  - descendants_only - The descendants_only value means that this entry affects only descendants, including indirect ones.
  - immediate_descendants_only - The immediate_descendants_only value means that this entry affects only direct descendants (sons)
			`,
		},
		"vital": schema.BoolAttribute{
			Optional:    true,
			Description: `Whether the ACE grants permission to register vital queue consumers (true grants both vital and non-vital; false grants only non-vital). Required when permissions is ["register_queue_consumer"]; must be omitted for all other permissions.`,
		},
	},
}

var DataSourceACLSchema = datasourceschema.NestedAttributeObject{
	Attributes: map[string]datasourceschema.Attribute{
		"action": datasourceschema.StringAttribute{
			Computed:    true,
			Description: "Either allow (allowing entry) or deny (denying entry).",
		},
		"subjects": datasourceschema.SetAttribute{
			Computed:    true,
			ElementType: types.StringType,
			Description: "A list of names of subjects (users or groups) to which the entry applies.",
		},
		"permissions": datasourceschema.SetAttribute{
			Computed:    true,
			ElementType: types.StringType,
			Description: `A list of access types also called permissions.
Supported permissions:
  - read - Means reading a value or getting information about an object or its attributes
  - write - Means changing an object's state or its attributes
  - use - Applies to accounts, pools, and bundles and means usage (that is, the ability to insert new objects into the quota of a given account, run operations in a pool, or move a dynamic table to a bundle)
  - administer - Means changing the object access descriptor
  - create - Applies only to schemas and means creating objects of this type
  - remove - Means removing an object
  - mount - Means mounting, unmounting, remounting, and resharding a dynamic table
  - manage - Applies only to operations (not to Cypress nodes) and means managing that operation or its jobs
  - modify_children - Means changing a node's children
  - register_queue_consumer - Means registering a queue consumer (must be the only permission in the ACE and requires the vital attribute)
`,
		},
		"inheritance_mode": datasourceschema.StringAttribute{
			Computed: true,
			Description: `The inheritance mode of this ACE.
Can be:
  - object_only - The object_only value means that this entry affects only the object itself
  - object_and_descendants - The object_and_descendants value means that this entry affects the object and all its descendants, including indirect ones
  - descendants_only - The descendants_only value means that this entry affects only descendants, including indirect ones.
  - immediate_descendants_only - The immediate_descendants_only value means that this entry affects only direct descendants (sons)
			`,
		},
		"vital": datasourceschema.BoolAttribute{
			Computed:    true,
			Description: "Whether the ACE grants permission to register vital queue consumers (true grants both vital and non-vital; false grants only non-vital). Present on register_queue_consumer entries; null otherwise.",
		},
	},
}
