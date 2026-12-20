package tabletcellbundle

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

type tabletCellBundleDataSource struct {
	client yt.Client
}

var (
	_ datasource.DataSource                     = &tabletCellBundleDataSource{}
	_ datasource.DataSourceWithConfigure        = &tabletCellBundleDataSource{}
	_ datasource.DataSourceWithConfigValidators = &tabletCellBundleDataSource{}
)

func NewTabletCellBundleDataSource() datasource.DataSource { return &tabletCellBundleDataSource{} }

func (d *tabletCellBundleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tablet_cell_bundle"
}

func (d *tabletCellBundleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(yt.Client)
	}
}

func (d *tabletCellBundleDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *tabletCellBundleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an existing YTsaurus tablet cell bundle by ID or name. Specify exactly one of id or name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Object ID, with or without the # prefix. Computed when looking up by name.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.NoneOf("#")},
			},
			"name": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Tablet cell bundle name. Computed when looking up by ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"node_tag_filter":   schema.StringAttribute{Computed: true, Description: "Filter selecting nodes for the bundle's tablet cells."},
			"tablet_cell_count": schema.Int64Attribute{Computed: true, Description: "Number of tablet cells in the bundle."},
			"acl": schema.ListNestedAttribute{
				Computed: true, NestedObject: acl.DataSourceACLSchema,
				Description: "Bundle access control entries.",
			},
			"options": schema.SingleNestedAttribute{
				Computed: true, Description: "Tablet cell bundle configuration options.",
				Attributes: map[string]schema.Attribute{
					"changelog_account":            schema.StringAttribute{Computed: true, Description: "Account storing changelogs."},
					"changelog_write_quorum":       schema.Int64Attribute{Computed: true, Description: "Changelog write quorum."},
					"changelog_read_quorum":        schema.Int64Attribute{Computed: true, Description: "Changelog read quorum."},
					"changelog_replication_factor": schema.Int64Attribute{Computed: true, Description: "Changelog replication factor."},
					"changelog_primary_medium":     schema.StringAttribute{Computed: true, Description: "Primary medium for changelogs."},
					"snapshot_account":             schema.StringAttribute{Computed: true, Description: "Account storing snapshots."},
					"snapshot_replication_factor":  schema.Int64Attribute{Computed: true, Description: "Snapshot replication factor."},
					"snapshot_primary_medium":      schema.StringAttribute{Computed: true, Description: "Primary medium for snapshots."},
				},
			},
			"resource_limits": schema.SingleNestedAttribute{
				Computed: true, Description: "Bundle resource limits.",
				Attributes: map[string]schema.Attribute{
					"tablet_count":         schema.Int64Attribute{Computed: true, Description: "Number of tablets."},
					"tablet_static_memory": schema.Int64Attribute{Computed: true, Description: "Memory limit for in-memory tablets, in bytes."},
				},
			},
		},
	}
}

func (d *tabletCellBundleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config TabletCellBundleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var bundle ytsaurus.TabletCellBundle
	var err error
	if !config.ID.IsNull() {
		err = ytsaurus.GetObjectByID(ctx, d.client, config.ID.ValueString(), &bundle)
	} else {
		p := ypath.Path("//sys/tablet_cell_bundles").Child(ytsaurus.EscapeYPathLiteral(config.Name.ValueString())).Attrs()
		err = d.client.GetNode(ctx, p, &bundle, nil)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading tablet_cell_bundle", fmt.Sprintf("Could not read tablet cell bundle: %s", err))
		return
	}

	state := toTabletCellBundleModel(bundle)
	if !config.ID.IsNull() {
		state.ID = config.ID
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
