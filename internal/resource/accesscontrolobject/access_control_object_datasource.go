package accesscontrolobject

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

type accessControlObjectDataSource struct {
	client yt.Client
}

var (
	_ datasource.DataSource                     = &accessControlObjectDataSource{}
	_ datasource.DataSourceWithConfigure        = &accessControlObjectDataSource{}
	_ datasource.DataSourceWithConfigValidators = &accessControlObjectDataSource{}
)

func NewAccessControlObjectDataSource() datasource.DataSource {
	return &accessControlObjectDataSource{}
}

func (d *accessControlObjectDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_control_object"
}

func (d *accessControlObjectDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(yt.Client)
	}
}

func (d *accessControlObjectDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
		datasourcevalidator.RequiredTogether(path.MatchRoot("name"), path.MatchRoot("namespace")),
	}
}

func (d *accessControlObjectDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an existing YTsaurus access control object (ACO) by ID or by namespace and name. Specify either id, or both namespace and name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Object ID, with or without the # prefix. Computed when looking up by namespace and name.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.NoneOf("#")},
			},
			"name": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Access control object name. Requires namespace. Computed when looking up by ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"namespace": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Access control object namespace name. Requires name. Computed when looking up by ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"principal_acl": schema.ListNestedAttribute{
				Computed:     true,
				NestedObject: acl.DataSourceACLSchema,
				Description:  "Access control entries stored in @principal_acl, governing access to entities bound to this access control object.",
			},
			"acl": schema.ListNestedAttribute{
				Computed:     true,
				NestedObject: acl.DataSourceACLSchema,
				Description:  "Access control entries stored in @acl, governing access to the access control object itself.",
			},
			"inherit_acl": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the access control object inherits its own @acl from its namespace.",
			},
		},
	}
}

func (d *accessControlObjectDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config AccessControlObjectModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var ytACO ytsaurus.AccessControlObject
	var err error
	if !config.ID.IsNull() {
		err = ytsaurus.GetObjectByID(ctx, d.client, config.ID.ValueString(), &ytACO)
	} else {
		p := objectPath(config.Namespace.ValueString(), config.Name.ValueString()).Attrs()
		err = d.client.GetNode(ctx, p, &ytACO, nil)
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading access_control_object",
			fmt.Sprintf("Could not read access control object: %s", err),
		)
		return
	}

	principalACL, diags := flattenDataSourceACL(ctx, ytACO.PrincipalACL)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	aclList, diags := flattenDataSourceACL(ctx, ytACO.ACL)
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
	// Preserve the configured spelling, including an optional # prefix.
	if !config.ID.IsNull() {
		state.ID = config.ID
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
