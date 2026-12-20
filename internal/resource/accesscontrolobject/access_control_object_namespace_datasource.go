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

type accessControlObjectNamespaceDataSource struct {
	client yt.Client
}

var (
	_ datasource.DataSource                     = &accessControlObjectNamespaceDataSource{}
	_ datasource.DataSourceWithConfigure        = &accessControlObjectNamespaceDataSource{}
	_ datasource.DataSourceWithConfigValidators = &accessControlObjectNamespaceDataSource{}
)

func NewAccessControlObjectNamespaceDataSource() datasource.DataSource {
	return &accessControlObjectNamespaceDataSource{}
}

func (d *accessControlObjectNamespaceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_control_object_namespace"
}

func (d *accessControlObjectNamespaceDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(yt.Client)
	}
}

func (d *accessControlObjectNamespaceDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *accessControlObjectNamespaceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an existing YTsaurus access control object namespace by ID or name. Specify exactly one of id or name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Object ID, with or without the # prefix. Computed when looking up by name.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.NoneOf("#")},
			},
			"name": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Access control object namespace name. Computed when looking up by ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"acl": schema.ListNestedAttribute{
				Computed:     true,
				NestedObject: acl.DataSourceACLSchema,
				Description:  "Namespace access control entries.",
			},
			"inherit_acl": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the namespace inherits its parent's ACL.",
			},
		},
	}
}

func (d *accessControlObjectNamespaceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config AccessControlObjectNamespaceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var ytNS ytsaurus.AccessControlObjectNamespace
	var err error
	if !config.ID.IsNull() {
		err = ytsaurus.GetObjectByID(ctx, d.client, config.ID.ValueString(), &ytNS)
	} else {
		p := namespacePath(config.Name.ValueString()).Attrs()
		err = d.client.GetNode(ctx, p, &ytNS, nil)
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading access_control_object_namespace",
			fmt.Sprintf("Could not read access control object namespace: %s", err),
		)
		return
	}

	aclList, diags := flattenDataSourceACL(ctx, ytNS.ACL)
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
	// Preserve the configured spelling, including an optional # prefix.
	if !config.ID.IsNull() {
		state.ID = config.ID
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
