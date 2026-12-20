package schedulerpool

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

type schedulerPoolDataSource struct {
	client yt.Client
}

var (
	_ datasource.DataSource                     = &schedulerPoolDataSource{}
	_ datasource.DataSourceWithConfigure        = &schedulerPoolDataSource{}
	_ datasource.DataSourceWithConfigValidators = &schedulerPoolDataSource{}
)

func NewSchedulerPoolDataSource() datasource.DataSource { return &schedulerPoolDataSource{} }

func (d *schedulerPoolDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduler_pool"
}

func (d *schedulerPoolDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(yt.Client)
	}
}

func (d *schedulerPoolDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
		datasourcevalidator.RequiredTogether(path.MatchRoot("name"), path.MatchRoot("pool_tree")),
	}
}

func (d *schedulerPoolDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resources := func(description string) schema.SingleNestedAttribute {
		return schema.SingleNestedAttribute{
			Computed: true, Description: description,
			Attributes: map[string]schema.Attribute{
				"cpu":    schema.Int64Attribute{Computed: true, Description: "CPU cores."},
				"memory": schema.Int64Attribute{Computed: true, Description: "Memory in bytes."},
			},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Reads an existing YTsaurus scheduler pool by ID or by name within a pool tree. Specify either id, or both name and pool_tree. Name lookup includes nested pools and does not require the parent hierarchy.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Object ID, with or without the # prefix. Computed when looking up by name.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.NoneOf("#")},
			},
			"name": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Pool name. Requires pool_tree. Computed when looking up by ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"pool_tree": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Pool tree name. Requires name. Computed when looking up by ID.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"acl": schema.ListNestedAttribute{
				Computed: true, NestedObject: acl.DataSourceACLSchema,
				Description: "Pool access control entries.",
			},
			"parent_name":                 schema.StringAttribute{Computed: true, Description: "Parent pool name; null for a top-level pool."},
			"max_running_operation_count": schema.Int64Attribute{Computed: true, Description: "Maximum number of running operations."},
			"max_operation_count":         schema.Int64Attribute{Computed: true, Description: "Maximum number of operations in all states."},
			"strong_guarantee_resources":  resources("Guaranteed pool resources."),
			"resource_limits":             resources("Pool resource limits."),
			"integral_guarantees": schema.SingleNestedAttribute{
				Computed: true, Description: "Integral guarantees configuration.",
				Attributes: map[string]schema.Attribute{
					"guarantee_type":            schema.StringAttribute{Computed: true, Description: "Integral guarantee type."},
					"resource_flow":             resources("Resource flow."),
					"burst_guarantee_resources": resources("Burst guarantee resources."),
				},
			},
			"forbid_immediate_operations": schema.BoolAttribute{Computed: true, Description: "Whether operations directly in this pool are prohibited."},
			"weight":                      schema.Float64Attribute{Computed: true, Description: "Pool scheduling weight."},
			"mode":                        schema.StringAttribute{Computed: true, Description: "Scheduling mode: fifo or fair_share."},
		},
	}
}

func (d *schedulerPoolDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config SchedulerPoolModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := config.ID.ValueString()
	if config.ID.IsNull() {
		var err error
		id, err = schedulerPoolIDByName(ctx, d.client, config.PoolTree.ValueString(), config.Name.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Error reading scheduler_pool", err.Error())
			return
		}
	}
	var pool ytsaurus.SchedulerPool
	if err := ytsaurus.GetObjectByID(ctx, d.client, id, &pool); err != nil {
		resp.Diagnostics.AddError("Error reading scheduler_pool", fmt.Sprintf("Could not read scheduler pool by ID %q: %s", id, err))
		return
	}

	state, diags := flattenSchedulerPool(ctx, pool)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !config.ID.IsNull() {
		state.ID = config.ID
	} else {
		state.PoolTree = config.PoolTree
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
