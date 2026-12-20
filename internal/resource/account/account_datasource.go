package account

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
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

type accountDataSource struct {
	client yt.Client
}

var (
	_ datasource.DataSource                     = &accountDataSource{}
	_ datasource.DataSourceWithConfigure        = &accountDataSource{}
	_ datasource.DataSourceWithConfigValidators = &accountDataSource{}
)

func NewAccountDataSource() datasource.DataSource { return &accountDataSource{} }

func (d *accountDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_account"
}

func (d *accountDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(yt.Client)
	}
}

func (d *accountDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *accountDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an existing YTsaurus account by ID or name. Specify exactly one of id or name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Object ID, with or without the # prefix. Computed when looking up by name.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.NoneOf("#")},
			},
			"name": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Account name. Computed when looking up by ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"acl": schema.ListNestedAttribute{
				Computed: true, NestedObject: acl.DataSourceACLSchema,
				Description: "Account access control entries.",
			},
			"parent_name": schema.StringAttribute{Computed: true, Description: "Parent account name; null for the root parent."},
			"inherit_acl": schema.BoolAttribute{Computed: true, Description: "Whether the account inherits its parent's ACL."},
			"resource_limits": schema.SingleNestedAttribute{
				Computed: true, Description: "Account resource limits.",
				Attributes: map[string]schema.Attribute{
					"node_count":           schema.Int64Attribute{Computed: true, Description: "Number of Cypress nodes."},
					"chunk_count":          schema.Int64Attribute{Computed: true, Description: "Number of chunks."},
					"tablet_count":         schema.Int64Attribute{Computed: true, Description: "Number of tablets."},
					"tablet_static_memory": schema.Int64Attribute{Computed: true, Description: "Memory limit for in-memory tablets, in bytes."},
					"disk_space_per_medium": schema.MapAttribute{
						Computed: true, ElementType: types.Int64Type, Description: "Disk space limit in bytes for each medium.",
					},
				},
			},
		},
	}
}

func (d *accountDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config AccountModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var account ytsaurus.Account
	var err error
	if !config.ID.IsNull() {
		err = ytsaurus.GetObjectByID(ctx, d.client, config.ID.ValueString(), &account)
	} else {
		p := ypath.Path("//sys/accounts").Child(ytsaurus.EscapeYPathLiteral(config.Name.ValueString())).Attrs()
		err = d.client.GetNode(ctx, p, &account, nil)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading account", fmt.Sprintf("Could not read account: %s", err))
		return
	}

	state, diags := flattenAccount(ctx, account)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Preserve the configured spelling, including an optional # prefix.
	if !config.ID.IsNull() {
		state.ID = config.ID
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
