package nodevalue

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

type nodeValueDataSource struct {
	client yt.Client
}

type nodeValueDataSourceModel struct {
	ID    types.String  `tfsdk:"id"`
	Path  types.String  `tfsdk:"path"`
	Value types.Dynamic `tfsdk:"value"`
}

var (
	_ datasource.DataSource                     = &nodeValueDataSource{}
	_ datasource.DataSourceWithConfigure        = &nodeValueDataSource{}
	_ datasource.DataSourceWithConfigValidators = &nodeValueDataSource{}
)

func NewNodeValueDataSource() datasource.DataSource { return &nodeValueDataSource{} }

func (d *nodeValueDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_value"
}

func (d *nodeValueDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(yt.Client)
	}
}

func (d *nodeValueDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("path")),
	}
}

func (d *nodeValueDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads a YTsaurus node value by object ID or YPath. Specify exactly one of id or path. Nodes do not have globally unique short names; use path to select a node, document key, or attribute. This data source only reads the value.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "Object ID, with or without the # prefix, or a path-based ID returned by a node_value resource or data source. When looking up by path, returns the target's ID or the supplied path if the target has no ID (for example, a document key or attribute).",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.NoneOf("#")},
			},
			"path": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "YPath to the node, document key, or attribute, for example //home/config, //home/config/key, or //home/node/@attribute. Paths rooted at #object-id are also accepted. Computed from @path when looking up by ID.",
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^(/$|//|#[^/]+)`), "must be an absolute YPath starting with // or #object-id, or the root path /"),
				},
			},
			"value": schema.DynamicAttribute{
				Computed: true, Description: "Current value as a Terraform primitive, object, tuple, or null. No merge or write is performed.",
			},
		},
	}
}

func (d *nodeValueDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config nodeValueDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := ypath.Path(config.Path.ValueString())
	pathBasedID := false
	if !config.ID.IsNull() {
		id := config.ID.ValueString()
		pathBasedID = strings.HasPrefix(id, "/") || (strings.HasPrefix(id, "#") && strings.Contains(id, "/"))
		if pathBasedID {
			p = ypath.Path(id)
		} else {
			p = ypath.Path("#" + strings.TrimPrefix(id, "#"))
		}
	}
	var value any
	if err := d.client.GetNode(ctx, p, &value, nil); err != nil {
		resp.Diagnostics.AddError("Error reading node_value", fmt.Sprintf("Could not read value at %q: %s", p, err))
		return
	}
	tfValue, err := dynamic.ValueFromGo(value)
	if err != nil {
		resp.Diagnostics.AddError("Error converting node_value", fmt.Sprintf("Could not convert value at %q: %s", p, err))
		return
	}
	state := nodeValueDataSourceModel{ID: config.ID, Path: config.Path, Value: tfValue}
	if config.ID.IsNull() {
		id, diags := readNodeValueID(ctx, d.client, p, p.String())
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		state.ID = types.StringValue(id)
	} else if pathBasedID {
		state.Path = types.StringValue(p.String())
	} else {
		var nodePath string
		if err := d.client.GetNode(ctx, p.Attr("path"), &nodePath, nil); err != nil {
			resp.Diagnostics.AddError("Error reading node_value", fmt.Sprintf("Could not read path for %q: %s", p, err))
			return
		}
		state.Path = types.StringValue(nodePath)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
