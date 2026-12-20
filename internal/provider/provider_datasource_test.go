package provider

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	frameworkprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yson"
	"go.ytsaurus.tech/yt/go/yt"
	"go.ytsaurus.tech/yt/go/yterrors"

	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

func TestNamedDataSources(t *testing.T) {
	for _, target := range []struct {
		name, root, attributes string
		want                   map[string]any
	}{
		{
			name: "ytsaurus_account", root: "//sys/accounts",
			attributes: `parent_name="root";inherit_acl=%true;resource_limits={node_count=42;chunk_count=100;tablet_count=12;tablet_static_memory=1024;disk_space_per_medium={default=9007199254740993}}`,
			want: map[string]any{
				"parent_name": nil, "inherit_acl": true,
				"resource_limits.node_count":                    int64(42),
				"resource_limits.disk_space_per_medium.default": int64(9007199254740993),
			},
		},
		{
			name: "ytsaurus_tablet_cell_bundle", root: "//sys/tablet_cell_bundles",
			attributes: `node_tag_filter="tablet";tablet_cell_count=3;options={changelog_account="sys";changelog_write_quorum=2;changelog_read_quorum=2;changelog_replication_factor=3;changelog_primary_medium="default";snapshot_account="sys";snapshot_replication_factor=3;snapshot_primary_medium="default"};resource_limits={tablet_count=12;tablet_static_memory=1024}`,
			want: map[string]any{
				"node_tag_filter": "tablet", "tablet_cell_count": int64(3),
				"options.changelog_account": "sys", "options.changelog_write_quorum": int64(2),
				"resource_limits.tablet_count": int64(12),
			},
		},
		{
			name: "ytsaurus_access_control_object_namespace", root: "//sys/access_control_object_namespaces",
			attributes: `inherit_acl=%false`,
			want: map[string]any{
				"inherit_acl": false,
			},
		},
	} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				label, name, id, escaped string
			}{
				{label: "name", name: "analytics", escaped: "analytics"},
				{label: "ID-shaped name", name: "a-b-c-d", escaped: "a-b-c-d"},
				{label: "hash-prefixed name", name: "#analytics", escaped: "#analytics"},
				{label: "escaped name", name: `team/ops@&*\[{`, escaped: `team\/ops\@\&\*\\\[\{`},
				{label: "ID", name: "analytics", id: "1-2-3-4"},
				{label: "prefixed ID", name: "analytics", id: "#1-2-3-4"},
			} {
				t.Run(tc.label, func(t *testing.T) {
					lookupPath := target.root + "/" + tc.escaped + "/@"
					config := map[string]any{"name": tc.name}
					wantID := "1-2-3-4"
					if tc.id != "" {
						lookupPath = "#1-2-3-4/@"
						config = map[string]any{"id": tc.id}
						wantID = tc.id
					}
					payload := fmt.Sprintf(`{id="1-2-3-4";name=%q;acl=[{action="allow";subjects=["team"];permissions=["read"];inheritance_mode="object_and_descendants"}];%s}`, tc.name, target.attributes)
					client := &dataSourceTestClient{responses: map[string]string{lookupPath: payload}}
					state := readDataSource(t, target.name, config, client)
					checkDataSourceFields(t, state, map[string]any{"id": wantID, "name": tc.name})
					checkDataSourceFields(t, state, target.want)
					entries := state["acl"].([]any)
					if len(entries) != 1 || entries[0].(map[string]any)["action"] != "allow" {
						t.Fatalf("unexpected ACL: %#v", entries)
					}
					if !slices.Equal(client.paths, []string{lookupPath}) {
						t.Fatalf("lookup paths = %v", client.paths)
					}
				})
			}
		})
	}
}

func TestSchedulerPoolDataSource(t *testing.T) {
	for _, tc := range []struct {
		label, treeName, treePath, poolName, tree, id string
	}{
		{label: "top-level", treeName: "default", treePath: "//sys/pool_trees/default", poolName: "analytics", tree: `{analytics=<id="1-2-3-4";name="analytics">{}}`},
		{label: "nested", treeName: "gpu", treePath: "//sys/pool_trees/gpu", poolName: "analytics", tree: `{parent=<id="2-3-4-5";name="parent">{child=<id="3-4-5-6";name="child">{analytics=<id="1-2-3-4";name="analytics">{}}}}`},
		{label: "escaped names", treeName: `gpu/fast@`, treePath: `//sys/pool_trees/gpu\/fast\@`, poolName: `team/ops@`, tree: `{"team/ops@"=<id="1-2-3-4";name="team/ops@">{}}`},
		{label: "ID", treeName: "default", poolName: "analytics", id: "1-2-3-4"},
		{label: "prefixed ID", treeName: "default", poolName: "analytics", id: "#1-2-3-4"},
		{label: "ID with escaped tree", treeName: `gpu/fast@\`, treePath: `//sys/pool_trees/gpu\/fast\@\\`, poolName: "analytics", id: "1-2-3-4"},
		{label: "ID with hex-escaped tree", treeName: "gpu", treePath: `//sys/pool_trees/\x67pu`, poolName: "analytics", id: "1-2-3-4"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			config := map[string]any{"name": tc.poolName, "pool_tree": tc.treeName}
			wantID := "1-2-3-4"
			wantPaths := []string{tc.treePath, "#1-2-3-4/@"}
			if tc.id != "" {
				config = map[string]any{"id": tc.id}
				wantID = tc.id
				wantPaths = []string{"#1-2-3-4/@"}
			}
			poolPath := tc.treePath + "/parent/analytics"
			if tc.treePath == "" {
				poolPath = "//sys/pool_trees/default/parent/analytics"
			}
			client := &dataSourceTestClient{responses: map[string]string{
				tc.treePath:  tc.tree,
				"#1-2-3-4/@": fmt.Sprintf(`{id="1-2-3-4";name=%q;path=%q;parent_name="parent";acl=[];weight=2.5;mode="fair_share";forbid_immediate_operations=%%true;max_running_operation_count=10;max_operation_count=20;strong_guarantee_resources={cpu=4;memory=1024};integral_guarantees={guarantee_type="burst";resource_flow={cpu=2};burst_guarantee_resources={cpu=8}};resource_limits={cpu=16;memory=4096}}`, tc.poolName, poolPath),
			}}
			state := readDataSource(t, "ytsaurus_scheduler_pool", config, client)
			checkDataSourceFields(t, state, map[string]any{
				"id": wantID, "name": tc.poolName, "pool_tree": tc.treeName, "parent_name": "parent",
				"weight": 2.5, "mode": "fair_share", "forbid_immediate_operations": true,
				"max_running_operation_count": int64(10), "max_operation_count": int64(20),
				"strong_guarantee_resources.cpu": int64(4), "resource_limits.memory": int64(4096),
				"integral_guarantees.guarantee_type": "burst", "integral_guarantees.resource_flow.cpu": int64(2),
				"integral_guarantees.burst_guarantee_resources.cpu": int64(8),
			})
			if !slices.Equal(client.paths, wantPaths) {
				t.Fatalf("lookup paths = %v, want %v", client.paths, wantPaths)
			}
		})
	}
}

func TestNodeValueDataSource(t *testing.T) {
	for _, tc := range []struct {
		label, path, id, value string
		noID                   bool
		want                   any
	}{
		{label: "document", path: "//home/config", value: `{enabled=%true;count=9007199254740993;nested={items=[1;"two";%false;#]}}`, want: map[string]any{"enabled": true, "count": int64(9007199254740993), "nested": map[string]any{"items": []any{int64(1), "two", false, nil}}}},
		{label: "document key", path: "//home/config/key", value: `"text"`, noID: true, want: "text"},
		{label: "attribute", path: "//home/node/@settings", value: `{enabled=%true}`, noID: true, want: map[string]any{"enabled": true}},
		{label: "ID-rooted attribute", path: "#1-2-3-4/@settings/enabled", value: `%true`, noID: true, want: true},
		{label: "null", path: "//home/config/key", value: `#`, noID: true, want: nil},
		{label: "empty object", path: "//home/config/key", value: `{}`, noID: true, want: map[string]any{}},
		{label: "empty list", path: "//home/config/key", value: `[]`, noID: true, want: []any{}},
		{label: "ID", path: "//home/config", id: "1-2-3-4", value: `42`, want: int64(42)},
		{label: "prefixed ID", path: "//home/config", id: "#1-2-3-4", value: `3.5`, want: 3.5},
		{label: "document key resource ID", path: "//home/config/key", id: "//home/config/key", value: `42`, noID: true, want: int64(42)},
		{label: "attribute resource ID", path: "#1-2-3-4/@owner", id: "#1-2-3-4/@owner", value: `"team"`, noID: true, want: "team"},
		{label: "Cypress root", path: "/", value: `{}`, want: map[string]any{}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			config := map[string]any{"path": tc.path}
			lookupPath := tc.path
			wantID := "1-2-3-4"
			if tc.id != "" {
				config = map[string]any{"id": tc.id}
				lookupPath = "#1-2-3-4"
				if tc.noID {
					lookupPath = tc.id
				}
				wantID = tc.id
			} else if tc.noID {
				wantID = tc.path
			}
			client := &dataSourceTestClient{responses: map[string]string{
				lookupPath:            tc.value,
				lookupPath + "/@id":   `"1-2-3-4"`,
				lookupPath + "/@path": fmt.Sprintf("%q", tc.path),
			}}
			if tc.noID {
				client.errors = map[string]error{lookupPath + "/@id": &yterrors.Error{Code: yterrors.CodeNoSuchAttribute, Message: "no id attribute"}}
			}
			state := readDataSource(t, "ytsaurus_node_value", config, client)
			checkDataSourceFields(t, state, map[string]any{"id": wantID, "path": tc.path, "value": tc.want})
		})
	}
}

func TestDataSourceNullOptionalFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		want map[string]any
	}{
		{"ytsaurus_tablet_cell_bundle", map[string]any{"options": nil, "resource_limits": nil, "node_tag_filter": nil}},
		{"ytsaurus_scheduler_pool", map[string]any{"resource_limits": nil, "integral_guarantees": nil, "strong_guarantee_resources": nil, "weight": nil, "parent_name": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &dataSourceTestClient{responses: map[string]string{"#1-2-3-4/@": `{id="1-2-3-4";name="default";path="//sys/pool_trees/default/pool";acl=[]}`}}
			state := readDataSource(t, tc.name, map[string]any{"id": "1-2-3-4"}, client)
			checkDataSourceFields(t, state, tc.want)
		})
	}
}

func TestDataSourceLookupValidation(t *testing.T) {
	type validationCase struct {
		label  string
		config map[string]any
		valid  bool
	}
	for _, name := range []string{
		"ytsaurus_account",
		"ytsaurus_tablet_cell_bundle",
		"ytsaurus_scheduler_pool",
		"ytsaurus_node_value",
		"ytsaurus_access_control_object_namespace",
		"ytsaurus_access_control_object",
	} {
		t.Run(name, func(t *testing.T) {
			key := "name"
			value := "analytics"
			if name == "ytsaurus_node_value" {
				key, value = "path", "//home/config"
			}
			cases := []validationCase{
				{"missing selector", nil, false},
				{"both selectors", map[string]any{"id": "1-2-3-4", key: value}, false},
				{"empty ID", map[string]any{"id": ""}, false},
				{"empty prefixed ID", map[string]any{"id": "#"}, false},
				{"empty name or path", map[string]any{key: ""}, false},
				{"unknown ID", map[string]any{"id": tftypes.UnknownValue}, true},
			}
			switch name {
			case "ytsaurus_scheduler_pool":
				cases = append(cases,
					validationCase{"name without tree", map[string]any{"name": value}, false},
					validationCase{"tree without name", map[string]any{"pool_tree": "default"}, false},
					validationCase{"ID with tree", map[string]any{"id": "1-2-3-4", "pool_tree": "default"}, false},
					validationCase{"empty tree", map[string]any{"name": value, "pool_tree": ""}, false},
					validationCase{"unknown name and tree", map[string]any{"name": tftypes.UnknownValue, "pool_tree": tftypes.UnknownValue}, true},
				)
			case "ytsaurus_access_control_object":
				cases = append(cases,
					validationCase{"name without namespace", map[string]any{"name": value}, false},
					validationCase{"namespace without name", map[string]any{"namespace": "queries"}, false},
					validationCase{"ID with namespace", map[string]any{"id": "1-2-3-4", "namespace": "queries"}, false},
					validationCase{"ID with name and namespace", map[string]any{"id": "1-2-3-4", "namespace": "queries", "name": value}, false},
					validationCase{"empty namespace", map[string]any{"name": value, "namespace": ""}, false},
					validationCase{"unknown name and namespace", map[string]any{"name": tftypes.UnknownValue, "namespace": tftypes.UnknownValue}, true},
				)
			default:
				cases = append(cases, validationCase{"unknown name or path", map[string]any{key: tftypes.UnknownValue}, true})
			}
			if name == "ytsaurus_node_value" {
				cases = append(cases, validationCase{"relative path", map[string]any{"path": "config"}, false})
			}
			server, schemas := newDataSourceTestServer(t, &dataSourceTestClient{})
			for _, tc := range cases {
				t.Run(tc.label, func(t *testing.T) {
					config := dataSourceConfig(t, schemas.DataSourceSchemas[name].ValueType(), tc.config)
					resp, err := server.ValidateDataResourceConfig(context.Background(), &tfprotov6.ValidateDataResourceConfigRequest{TypeName: name, Config: config})
					if err != nil {
						t.Fatal(err)
					}
					hasError := dataSourceErrorText(resp.Diagnostics) != ""
					if hasError == tc.valid {
						t.Fatalf("valid=%v, diagnostics: %s", tc.valid, dataSourceErrorText(resp.Diagnostics))
					}
				})
			}
		})
	}
}

func TestDataSourceReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		config   map[string]any
		client   *dataSourceTestClient
		wantText string
	}{
		{"ytsaurus_account", map[string]any{"name": "missing"}, &dataSourceTestClient{errors: map[string]error{"//sys/accounts/missing/@": errors.New("no such account")}}, "no such account"},
		{"ytsaurus_tablet_cell_bundle", map[string]any{"id": "1-2-3-4"}, &dataSourceTestClient{errors: map[string]error{"#1-2-3-4/@": errors.New("access denied")}}, "access denied"},
		{"ytsaurus_scheduler_pool", map[string]any{"name": "missing", "pool_tree": "default"}, &dataSourceTestClient{responses: map[string]string{"//sys/pool_trees/default": `{}`}}, "was not found"},
		{"ytsaurus_scheduler_pool", map[string]any{"name": "default", "pool_tree": "default"}, &dataSourceTestClient{responses: map[string]string{"//sys/pool_trees/default": `<id="1-2-3-4";name="default">{}`}}, "was not found"},
		{"ytsaurus_scheduler_pool", map[string]any{"name": "pool", "pool_tree": "missing"}, &dataSourceTestClient{errors: map[string]error{"//sys/pool_trees/missing": errors.New("no such tree")}}, "no such tree"},
		{"ytsaurus_node_value", map[string]any{"path": "//home/missing"}, &dataSourceTestClient{errors: map[string]error{"//home/missing": errors.New("no such node")}}, "no such node"},
		{"ytsaurus_node_value", map[string]any{"path": "//home/config"}, &dataSourceTestClient{responses: map[string]string{"//home/config": `42`}, errors: map[string]error{"//home/config/@id": errors.New("access denied")}}, "access denied"},
		{"ytsaurus_node_value", map[string]any{"id": "1-2-3-4"}, &dataSourceTestClient{responses: map[string]string{"#1-2-3-4": `42`}, errors: map[string]error{"#1-2-3-4/@path": errors.New("access denied")}}, "access denied"},
		{"ytsaurus_access_control_object_namespace", map[string]any{"name": "missing"}, &dataSourceTestClient{errors: map[string]error{"//sys/access_control_object_namespaces/missing/@": errors.New("no such namespace")}}, "no such namespace"},
		{"ytsaurus_access_control_object_namespace", map[string]any{"id": "1-2-3-4"}, &dataSourceTestClient{errors: map[string]error{"#1-2-3-4/@": errors.New("access denied")}}, "access denied"},
		{"ytsaurus_access_control_object", map[string]any{"namespace": "queries", "name": "missing"}, &dataSourceTestClient{errors: map[string]error{"//sys/access_control_object_namespaces/queries/missing/@": errors.New("no such object")}}, "no such object"},
		{"ytsaurus_access_control_object", map[string]any{"id": "1-2-3-4"}, &dataSourceTestClient{errors: map[string]error{"#1-2-3-4/@": errors.New("access denied")}}, "access denied"},
	} {
		t.Run(tc.name+"/"+tc.wantText, func(t *testing.T) {
			server, schemas := newDataSourceTestServer(t, tc.client)
			config := dataSourceConfig(t, schemas.DataSourceSchemas[tc.name].ValueType(), tc.config)
			resp, err := server.ReadDataSource(context.Background(), &tfprotov6.ReadDataSourceRequest{TypeName: tc.name, Config: config})
			if err != nil {
				t.Fatal(err)
			}
			if got := dataSourceErrorText(resp.Diagnostics); !strings.Contains(got, tc.wantText) {
				t.Fatalf("wanted error %q, got %q", tc.wantText, got)
			}
		})
	}
}

// Exercise the actual Terraform protocol, including framework validation and
// state encoding. The fake YT client only implements reads; a write would panic.
type dataSourceTestProvider struct {
	frameworkprovider.Provider
	client yt.Client
}

func (p *dataSourceTestProvider) Configure(_ context.Context, _ frameworkprovider.ConfigureRequest, resp *frameworkprovider.ConfigureResponse) {
	resp.DataSourceData = p.client
}

func newDataSourceTestServer(t *testing.T, client yt.Client) (tfprotov6.ProviderServer, *tfprotov6.GetProviderSchemaResponse) {
	t.Helper()
	ctx := context.Background()
	server := providerserver.NewProtocol6(&dataSourceTestProvider{Provider: New(), client: client})()
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if msg := dataSourceErrorText(schemas.Diagnostics); msg != "" {
		t.Fatal(msg)
	}
	resp, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{Config: dataSourceConfig(t, schemas.Provider.ValueType(), nil)})
	if err != nil {
		t.Fatal(err)
	}
	if msg := dataSourceErrorText(resp.Diagnostics); msg != "" {
		t.Fatal(msg)
	}
	return server, schemas
}

func dataSourceConfig(t *testing.T, typ tftypes.Type, values map[string]any) *tfprotov6.DynamicValue {
	t.Helper()
	attrs := map[string]tftypes.Value{}
	for name, attrType := range typ.(tftypes.Object).AttributeTypes {
		attrs[name] = tftypes.NewValue(attrType, values[name])
	}
	value, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, attrs))
	if err != nil {
		t.Fatal(err)
	}
	return &value
}

func readDataSource(t *testing.T, name string, values map[string]any, client yt.Client) map[string]any {
	t.Helper()
	ctx := context.Background()
	server, schemas := newDataSourceTestServer(t, client)
	typ := schemas.DataSourceSchemas[name].ValueType()
	config := dataSourceConfig(t, typ, values)
	validation, err := server.ValidateDataResourceConfig(ctx, &tfprotov6.ValidateDataResourceConfigRequest{TypeName: name, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	if msg := dataSourceErrorText(validation.Diagnostics); msg != "" {
		t.Fatal(msg)
	}
	resp, err := server.ReadDataSource(ctx, &tfprotov6.ReadDataSourceRequest{TypeName: name, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	if msg := dataSourceErrorText(resp.Diagnostics); msg != "" {
		t.Fatal(msg)
	}
	state, err := resp.State.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	if !state.IsFullyKnown() {
		t.Fatalf("state contains unknown values: %s", state)
	}
	result, err := dynamic.ToGo(state)
	if err != nil {
		t.Fatal(err)
	}
	return result.(map[string]any)
}

func checkDataSourceFields(t *testing.T, state, expected map[string]any) {
	t.Helper()
	for field, want := range expected {
		var got any = state
		for _, part := range strings.Split(field, ".") {
			fields, ok := got.(map[string]any)
			if !ok {
				t.Fatalf("cannot read %s from %#v", field, got)
			}
			got, ok = fields[part]
			if !ok {
				t.Fatalf("missing field %s in %#v", field, fields)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, want %#v", field, got, want)
		}
	}
}

func dataSourceErrorText(diags []*tfprotov6.Diagnostic) string {
	var messages []string
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			messages = append(messages, d.Summary+": "+d.Detail)
		}
	}
	return strings.Join(messages, "\n")
}

type dataSourceTestClient struct {
	yt.Client
	responses map[string]string
	errors    map[string]error
	paths     []string
}

func (c *dataSourceTestClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	key := fmt.Sprint(p)
	c.paths = append(c.paths, key)
	if err := c.errors[key]; err != nil {
		return err
	}
	data, ok := c.responses[key]
	if !ok {
		return fmt.Errorf("unexpected lookup: %s", p)
	}
	return yson.Unmarshal([]byte(data), result)
}
