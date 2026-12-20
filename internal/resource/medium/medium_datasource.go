package medium

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

type mediumDataSource struct {
	client yt.Client
}

var (
	_ datasource.DataSource                     = &mediumDataSource{}
	_ datasource.DataSourceWithConfigure        = &mediumDataSource{}
	_ datasource.DataSourceWithConfigValidators = &mediumDataSource{}
)

func NewMediumDataSource() datasource.DataSource {
	return &mediumDataSource{}
}

func (d *mediumDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_medium"
}

func (d *mediumDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	d.client = req.ProviderData.(yt.Client)
}

func (d *mediumDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(
			path.MatchRoot("id"),
			path.MatchRoot("name"),
		),
	}
}

func (d *mediumDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: `
Different media types (HDD, SDD, RAM) are logically combined into special entities referred to as media.

More information:
https://ytsaurus.tech/docs/en/user-guide/storage/media`,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "ObjectID in the YTsaurus cluster, can be found in an object's @id attribute. Exactly one of id or name must be specified.",
			},
			"name": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "YTsaurus medium name. Exactly one of id or name must be specified.",
			},
			"acl": schema.ListNestedAttribute{
				Computed:     true,
				NestedObject: acl.DataSourceACLSchema,
				Description:  "A list of ACE records. More information: https://ytsaurus.tech/docs/en/user-guide/storage/access-control.",
			},
			"disk_family_whitelist": schema.ListAttribute{
				Computed:    true,
				ElementType: types.StringType,
				Description: "A list of disk_families allowed for the medium.",
			},
			"config": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "The medium options.",
				Attributes: map[string]schema.Attribute{
					"max_erasure_replicas_per_rack": schema.Int64Attribute{
						Computed:    true,
						Description: "Maximum number of erasure chunk replicas to store in a rack.",
					},
					"max_journal_replicas_per_rack": schema.Int64Attribute{
						Computed:    true,
						Description: "Maximum number of journal chunk replicas to store in a rack.",
					},
					"max_regular_replicas_per_rack": schema.Int64Attribute{
						Computed:    true,
						Description: "Maximum number of regular chunk replicas to store in a rack.",
					},
					"max_replicas_per_rack": schema.Int64Attribute{
						Computed:    true,
						Description: "Maximum number of replicas to store in a rack.",
					},
					"max_replication_factor": schema.Int64Attribute{
						Computed:    true,
						Description: "Maximum replication factor for the medium.",
					},
					"prefer_local_host_for_dynamic_tables": schema.BoolAttribute{
						Computed:    true,
						Description: "Prefer to store dynamic table data on local disks.",
					},
				},
			},
		},
	}
}

func (d *mediumDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config mediumModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var medium ytsaurus.Medium
	id := config.ID.ValueString()
	name := config.Name.ValueString()

	switch {
	case id == "" && name == "":
		resp.Diagnostics.AddError(
			"Missing medium lookup key",
			"Specify exactly one of id or name.",
		)
		return
	case id != "" && name != "":
		resp.Diagnostics.AddError(
			"Ambiguous medium lookup key",
			"Specify exactly one of id or name, not both.",
		)
		return
	case id != "":
		if err := ytsaurus.GetObjectByID(ctx, d.client, id, &medium); err != nil {
			resp.Diagnostics.AddError(
				"Error reading medium",
				fmt.Sprintf(
					"Could not read medium by id %q, unexpected error: %q",
					id,
					err.Error(),
				),
			)
			return
		}
	default:
		mediumPath := ypath.Path("//sys/media").Child(name).Attrs()
		if err := d.client.GetNode(ctx, mediumPath, &medium, nil); err != nil {
			resp.Diagnostics.AddError(
				"Error reading medium",
				fmt.Sprintf(
					"Could not read medium by name %q at path %q, unexpected error: %q",
					name,
					mediumPath.String(),
					err.Error(),
				),
			)
			return
		}
	}

	state := toMediumModel(medium)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
