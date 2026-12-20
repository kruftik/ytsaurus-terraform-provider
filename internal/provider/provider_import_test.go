package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yson"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestNamedResourceImport(t *testing.T) {
	for _, target := range []struct {
		resource string
		root     string
	}{
		{"ytsaurus_user", "//sys/users"},
		{"ytsaurus_account", "//sys/accounts"},
		{"ytsaurus_medium", "//sys/media"},
		{"ytsaurus_tablet_cell_bundle", "//sys/tablet_cell_bundles"},
		{"ytsaurus_access_control_object_namespace", "//sys/access_control_object_namespaces"},
	} {
		t.Run(target.resource, func(t *testing.T) {
			for _, tc := range []struct {
				name     string
				importID string
				child    string
				readErr  error
				result   string
				wantErr  string
			}{
				{name: "name", importID: "analytics", child: "analytics", result: "1-2-3-4"},
				{name: "ID-shaped name", importID: "a-b-c-d", child: "a-b-c-d", result: "1-2-3-4"},
				{name: "prefixed ID", importID: "#1-2-3-4", result: "1-2-3-4"},
				{name: "special characters", importID: `team/ops@&*\[{`, child: `team\/ops\@\&\*\\\[\{`, result: "1-2-3-4"},
				{name: "missing object", importID: "missing", child: "missing", readErr: errors.New("no such object"), wantErr: "no such object"},
				{name: "lookup failure", importID: "analytics", child: "analytics", readErr: errors.New("access denied"), wantErr: "access denied"},
				{name: "empty ID from server", importID: "analytics", child: "analytics", wantErr: "empty object ID"},
				{name: "empty identifier", wantErr: "import identifier must be"},
				{name: "empty prefixed ID", importID: "#", wantErr: "import identifier must be"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					client := &importTestClient{readErr: tc.readErr, responses: map[string]string{}}
					var wantPaths []string
					if tc.child != "" {
						p := target.root + "/" + tc.child + "/@id"
						client.responses[p] = fmt.Sprintf("%q", tc.result)
						wantPaths = []string{p}
					}
					resp := importTestResource(t, target.resource, tc.importID, client)
					checkImportResult(t, resp, tc.result, tc.wantErr)
					if !slices.Equal(client.paths, wantPaths) {
						t.Fatalf("lookup paths = %v, want %v", client.paths, wantPaths)
					}
				})
			}
		})
	}
}

func TestSchedulerPoolImport(t *testing.T) {
	for _, tc := range []struct {
		name     string
		importID string
		root     string
		tree     string
		readErr  error
		wantID   string
		wantErr  string
	}{
		{
			name: "top-level pool", importID: "default/analytics", root: "//sys/pool_trees/default",
			tree: `{analytics=<id="1-2-3-4";name="analytics">{}}`, wantID: "1-2-3-4",
		},
		{
			name: "nested pool", importID: "default/analytics", root: "//sys/pool_trees/default",
			tree: `{parent=<id="2-3-4-5";name="parent">{child=<id="3-4-5-6";name="child">{analytics=<id="1-2-3-4";name="analytics">{}}}}`, wantID: "1-2-3-4",
		},
		{
			name: "explicit other tree", importID: "gpu/analytics", root: "//sys/pool_trees/gpu",
			tree: `{analytics=<id="9-8-7-6";name="analytics">{}}`, wantID: "9-8-7-6",
		},
		{
			name: "ID-shaped pool name", importID: "default/a-b-c-d", root: "//sys/pool_trees/default",
			tree: `{"a-b-c-d"=<id="1-2-3-4";name="a-b-c-d">{}}`, wantID: "1-2-3-4",
		},
		{
			name: "special characters", importID: `gpu@&*\[{/team/ops@&*\[{`, root: `//sys/pool_trees/gpu\@\&\*\\\[\{`,
			tree: `{"team/ops@&*\\[{"=<id="1-2-3-4";name="team/ops@&*\\[{">{}}`, wantID: "1-2-3-4",
		},
		{name: "prefixed ID", importID: "#1-2-3-4", wantID: "1-2-3-4"},
		{name: "empty identifier", wantErr: "pool_tree/pool_name"},
		{name: "missing tree", importID: "analytics", wantErr: "pool_tree/pool_name"},
		{name: "empty tree", importID: "/analytics", wantErr: "pool_tree/pool_name"},
		{name: "empty pool name", importID: "default/", wantErr: "pool_tree/pool_name"},
		{name: "empty prefixed ID", importID: "#", wantErr: "import identifier must be"},
		{
			name: "missing pool", importID: "default/missing", root: "//sys/pool_trees/default",
			tree: `{analytics=<id="1-2-3-4";name="analytics">{}}`, wantErr: `pool "missing" was not found in tree "default"`,
		},
		{
			name: "tree is not a pool", importID: "default/default", root: "//sys/pool_trees/default",
			tree: `<id="1-2-3-4";name="default">{}`, wantErr: "was not found",
		},
		{
			name: "lookup failure", importID: "default/analytics", root: "//sys/pool_trees/default",
			readErr: errors.New("access denied"), wantErr: "access denied",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &importTestClient{readErr: tc.readErr, responses: map[string]string{tc.root: tc.tree}}
			resp := importTestResource(t, "ytsaurus_scheduler_pool", tc.importID, client)
			checkImportResult(t, resp, tc.wantID, tc.wantErr)
			var wantPaths []string
			if tc.root != "" {
				wantPaths = []string{tc.root}
				if len(client.options) != 1 || client.options[0] == nil || !slices.Equal(client.options[0].Attributes, []string{"opaque", "id", "name"}) {
					t.Fatalf("unexpected tree lookup options: %+v", client.options)
				}
			}
			if !slices.Equal(client.paths, wantPaths) {
				t.Fatalf("lookup paths = %v, want %v", client.paths, wantPaths)
			}
		})
	}
}

func importTestResource(t *testing.T, resourceName, importID string, client yt.Client) resource.ImportStateResponse {
	t.Helper()
	ctx := context.Background()
	for _, newResource := range New().Resources(ctx) {
		r := newResource()
		var metadata resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "ytsaurus"}, &metadata)
		if metadata.TypeName != resourceName {
			continue
		}
		var schemaResp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
		if schemaResp.Diagnostics.HasError() {
			t.Fatal(schemaResp.Diagnostics)
		}
		var configureResp resource.ConfigureResponse
		r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{ProviderData: client}, &configureResp)
		if configureResp.Diagnostics.HasError() {
			t.Fatal(configureResp.Diagnostics)
		}
		stateType := schemaResp.Schema.Type().TerraformType(ctx)
		values := make(map[string]tftypes.Value)
		for name, typ := range stateType.(tftypes.Object).AttributeTypes {
			values[name] = tftypes.NewValue(typ, nil)
		}
		resp := resource.ImportStateResponse{State: tfsdk.State{
			Schema: schemaResp.Schema,
			Raw:    tftypes.NewValue(stateType, values),
		}}
		r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: importID}, &resp)
		return resp
	}
	t.Fatalf("resource %q is not registered", resourceName)
	return resource.ImportStateResponse{}
}

func checkImportResult(t *testing.T, resp resource.ImportStateResponse, wantID, wantErr string) {
	t.Helper()
	var id types.String
	if diags := resp.State.GetAttribute(context.Background(), path.Root("id"), &id); diags.HasError() {
		t.Fatal(diags)
	}
	if wantErr != "" {
		if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), wantErr) {
			t.Fatalf("expected error containing %q, got %v", wantErr, resp.Diagnostics)
		}
		if !id.IsNull() {
			t.Fatalf("failed import set ID to %s", id)
		}
		return
	}
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if id.ValueString() != wantID {
		t.Fatalf("imported ID = %s, want %q", id, wantID)
	}
}

type importTestClient struct {
	yt.Client
	responses map[string]string
	readErr   error
	paths     []string
	options   []*yt.GetNodeOptions
}

func (c *importTestClient) GetNode(_ context.Context, p ypath.YPath, result any, opts *yt.GetNodeOptions) error {
	c.paths = append(c.paths, fmt.Sprint(p))
	c.options = append(c.options, opts)
	if c.readErr != nil {
		return c.readErr
	}
	data, ok := c.responses[fmt.Sprint(p)]
	if !ok {
		return fmt.Errorf("unexpected lookup: %s", p)
	}
	return yson.Unmarshal([]byte(data), result)
}
