package provider

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"testing"

	frameworkprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"go.ytsaurus.tech/yt/go/guid"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yson"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestResourceACLValidation(t *testing.T) {
	server, schemas := newResourceTestServer(t, &aclResourceTestClient{})

	for _, tc := range []struct {
		label       string
		resource    string
		baseConfig  map[string]any
		aces        []map[string]any
		wantValid   bool
		wantErrPart string
	}{
		{
			label:      "map_node register_queue_consumer vital true",
			resource:   "ytsaurus_map_node",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"consumer_sa"},
				"permissions": []any{"register_queue_consumer"},
				"vital":       true,
			}},
			wantValid: true,
		},
		{
			label:      "map_node register_queue_consumer vital false",
			resource:   "ytsaurus_map_node",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"consumer_sa"},
				"permissions": []any{"register_queue_consumer"},
				"vital":       false,
			}},
			wantValid: true,
		},
		{
			label:      "node_acl register_queue_consumer vital unknown deferred",
			resource:   "ytsaurus_node_acl",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"consumer_sa"},
				"permissions": []any{"register_queue_consumer"},
				"vital":       tftypes.UnknownValue,
			}},
			wantValid: true,
		},
		{
			label:      "node_acl normal permission vital unknown deferred",
			resource:   "ytsaurus_node_acl",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"users"},
				"permissions": []any{"read"},
				"vital":       tftypes.UnknownValue,
			}},
			wantValid: true,
		},
		{
			label:      "node_acl register_queue_consumer vital omitted rejected",
			resource:   "ytsaurus_node_acl",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"consumer_sa"},
				"permissions": []any{"register_queue_consumer"},
			}},
			wantValid:   false,
			wantErrPart: `Attribute "vital" must be specified`,
		},
		{
			label:      "map_node register_queue_consumer combined with other permission rejected",
			resource:   "ytsaurus_map_node",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"consumer_sa"},
				"permissions": []any{"register_queue_consumer", "read"},
				"vital":       true,
			}},
			wantValid:   false,
			wantErrPart: `cannot be combined with other permissions`,
		},
		{
			label:      "map_node vital true without register_queue_consumer rejected",
			resource:   "ytsaurus_map_node",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"users"},
				"permissions": []any{"read"},
				"vital":       true,
			}},
			wantValid:   false,
			wantErrPart: `can only be specified when permissions is ["register_queue_consumer"]`,
		},
		{
			label:      "node_acl vital false without register_queue_consumer rejected",
			resource:   "ytsaurus_node_acl",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"users"},
				"permissions": []any{"read"},
				"vital":       false,
			}},
			wantValid:   false,
			wantErrPart: `can only be specified when permissions is ["register_queue_consumer"]`,
		},
		{
			label:      "map_node invalid permission rejected",
			resource:   "ytsaurus_map_node",
			baseConfig: map[string]any{"path": "//home/queue_dir"},
			aces: []map[string]any{{
				"action":      "allow",
				"subjects":    []any{"users"},
				"permissions": []any{"not_a_real_permission"},
			}},
			wantValid: false,
		},
	} {
		t.Run(tc.label, func(t *testing.T) {
			typ := schemas.ResourceSchemas[tc.resource].ValueType()
			cfg := buildResourceValue(t, typ, tc.baseConfig, tc.aces)
			dv, err := tfprotov6.NewDynamicValue(typ, cfg)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
				TypeName: tc.resource,
				Config:   &dv,
			})
			if err != nil {
				t.Fatal(err)
			}
			errText := diagErrorText(resp.Diagnostics)
			if (errText == "") != tc.wantValid {
				t.Fatalf("wantValid=%v, diagnostics=%q", tc.wantValid, errText)
			}
			if tc.wantErrPart != "" && !strings.Contains(errText, tc.wantErrPart) {
				t.Fatalf("expected diagnostics containing %q, got %q", tc.wantErrPart, errText)
			}
		})
	}
}

func TestDataSourcesReadRegisterQueueConsumerAndVital(t *testing.T) {
	aclYSON := `acl=[` +
		`{action="allow";subjects=["readers"];permissions=["read"];inheritance_mode="object_and_descendants"};` +
		`{action="allow";subjects=["vital_sa"];permissions=["register_queue_consumer"];inheritance_mode="object_and_descendants";vital=%true};` +
		`{action="allow";subjects=["nonvital_sa"];permissions=["register_queue_consumer"];inheritance_mode="object_only";vital=%false}` +
		`]`

	for _, tc := range []struct {
		name       string
		config     map[string]any
		lookupPath string
		payload    string
	}{
		{
			name:       "ytsaurus_account",
			config:     map[string]any{"name": "analytics"},
			lookupPath: "//sys/accounts/analytics/@",
			payload:    fmt.Sprintf(`{id="1-2-3-4";name="analytics";parent_name="root";inherit_acl=%%true;resource_limits={node_count=1;chunk_count=2;tablet_count=3;tablet_static_memory=4;disk_space_per_medium={default=5}};%s}`, aclYSON),
		},
		{
			name:       "ytsaurus_tablet_cell_bundle",
			config:     map[string]any{"name": "default"},
			lookupPath: "//sys/tablet_cell_bundles/default/@",
			payload:    fmt.Sprintf(`{id="1-2-3-4";name="default";tablet_cell_count=1;%s}`, aclYSON),
		},
		{
			name:       "ytsaurus_scheduler_pool",
			config:     map[string]any{"id": "1-2-3-4"},
			lookupPath: "#1-2-3-4/@",
			payload:    fmt.Sprintf(`{id="1-2-3-4";name="pool";path="//sys/pool_trees/default/pool";%s}`, aclYSON),
		},
		{
			name:       "ytsaurus_medium",
			config:     map[string]any{"name": "default"},
			lookupPath: "//sys/media/default/@",
			payload:    fmt.Sprintf(`{id="1-2-3-4";name="default";config={max_erasure_replicas_per_rack=1;max_journal_replicas_per_rack=1;max_regular_replicas_per_rack=1;max_replicas_per_rack=1;max_replication_factor=1;prefer_local_host_for_dynamic_tables=%%true};%s}`, aclYSON),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &dataSourceTestClient{responses: map[string]string{tc.lookupPath: tc.payload}}
			state := readDataSource(t, tc.name, tc.config, client)
			entries := state["acl"].([]any)
			if len(entries) != 3 {
				t.Fatalf("expected 3 ACL entries, got %#v", entries)
			}

			first := entries[0].(map[string]any)
			if first["vital"] != nil {
				t.Fatalf("expected first ACE vital=nil, got %#v", first["vital"])
			}

			second := entries[1].(map[string]any)
			if second["vital"] != true {
				t.Fatalf("expected second ACE vital=true, got %#v", second["vital"])
			}
			if got := second["permissions"].([]any); len(got) != 1 || got[0] != "register_queue_consumer" {
				t.Fatalf("unexpected second ACE permissions: %#v", got)
			}

			third := entries[2].(map[string]any)
			if third["vital"] != false {
				t.Fatalf("expected third ACE vital=false, got %#v", third["vital"])
			}
		})
	}
}

func TestMapNodeAndNodeACLRoundTripVitalOverYSON(t *testing.T) {
	ctx := context.Background()

	t.Run("ytsaurus_map_node", func(t *testing.T) {
		nodeID := guid.New()
		client := &aclResourceTestClient{
			createdID: nodeID,
			attrs: map[string]map[string][]byte{
				"#" + nodeID.String(): {
					"path":        mustMarshalYSON(t, "//home/queues"),
					"account":     mustMarshalYSON(t, "default"),
					"inherit_acl": mustMarshalYSON(t, true),
					"opaque":      mustMarshalYSON(t, false),
				},
			},
			exists: map[string]bool{
				"#" + nodeID.String(): true,
			},
		}

		server, schemas := newResourceTestServer(t, client)
		typ := schemas.ResourceSchemas["ytsaurus_map_node"].ValueType()
		aces := []map[string]any{
			{
				"action":           "allow",
				"subjects":         []any{"users"},
				"permissions":      []any{"read"},
				"inheritance_mode": "object_and_descendants",
			},
			{
				"action":           "allow",
				"subjects":         []any{"vital_sa"},
				"permissions":      []any{"register_queue_consumer"},
				"inheritance_mode": "object_and_descendants",
				"vital":            true,
			},
			{
				"action":           "allow",
				"subjects":         []any{"nonvital_sa"},
				"permissions":      []any{"register_queue_consumer"},
				"inheritance_mode": "object_only",
				"vital":            false,
			},
		}
		planVal := buildResourceValue(t, typ, map[string]any{
			"id":          tftypes.UnknownValue,
			"path":        "//home/queues",
			"account":     "default",
			"inherit_acl": true,
			"opaque":      false,
		}, aces)

		priorDV, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, nil))
		if err != nil {
			t.Fatal(err)
		}
		planDV, err := tfprotov6.NewDynamicValue(typ, planVal)
		if err != nil {
			t.Fatal(err)
		}

		applyResp, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
			TypeName:     "ytsaurus_map_node",
			PriorState:   &priorDV,
			PlannedState: &planDV,
		})
		if err != nil {
			t.Fatal(err)
		}
		if msg := diagErrorText(applyResp.Diagnostics); msg != "" {
			t.Fatalf("ApplyResourceChange error: %s", msg)
		}

		// Verify wire YSON stored in fake YT server preserves vital=%true, vital=%false, and omits vital when unset.
		storedRaw := mustUnmarshalRawACL(t, client.attrs["#"+nodeID.String()]["acl"])
		if len(storedRaw) != 3 {
			t.Fatalf("expected 3 stored ACEs, got %#v", storedRaw)
		}
		if _, hasVital := storedRaw[0]["vital"]; hasVital {
			t.Fatalf("expected normal ACE to omit vital in YSON, got %#v", storedRaw[0])
		}
		if storedRaw[1]["vital"] != true {
			t.Fatalf("expected second ACE vital=true in YSON, got %#v", storedRaw[1])
		}
		if storedRaw[2]["vital"] != false {
			t.Fatalf("expected third ACE vital=false in YSON, got %#v", storedRaw[2])
		}

		readResp, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
			TypeName:     "ytsaurus_map_node",
			CurrentState: applyResp.NewState,
		})
		if err != nil {
			t.Fatal(err)
		}
		if msg := diagErrorText(readResp.Diagnostics); msg != "" {
			t.Fatalf("ReadResource error: %s", msg)
		}
		refreshed, err := readResp.NewState.Unmarshal(typ)
		if err != nil {
			t.Fatal(err)
		}
		gotMap := tfValueToGo(t, refreshed).(map[string]any)
		gotACL := gotMap["acl"].([]any)
		if len(gotACL) != 3 ||
			gotACL[0].(map[string]any)["vital"] != nil ||
			gotACL[1].(map[string]any)["vital"] != true ||
			gotACL[2].(map[string]any)["vital"] != false {
			t.Fatalf("unexpected refreshed ACL: %#v", gotACL)
		}
	})

	t.Run("ytsaurus_node_acl", func(t *testing.T) {
		nodeID := "11-22-33-44"
		existingManual := []yt.ACE{{
			Action:          yt.ActionAllow,
			Subjects:        []string{"manual_consumer"},
			Permissions:     []string{yt.PermissionRegisterQueueConsumer},
			InheritanceMode: "object_and_descendants",
			Vital:           boolPtr(true),
		}}
		aclBytes := mustMarshalYSON(t, existingManual)
		client := &aclResourceTestClient{
			attrs: map[string]map[string][]byte{
				"//home/queues": {
					"id":  mustMarshalYSON(t, nodeID),
					"acl": aclBytes,
				},
				"#" + nodeID: {
					"id":  mustMarshalYSON(t, nodeID),
					"acl": aclBytes,
				},
			},
			exists: map[string]bool{
				"//home/queues": true,
				"#" + nodeID:    true,
			},
		}

		server, schemas := newResourceTestServer(t, client)
		typ := schemas.ResourceSchemas["ytsaurus_node_acl"].ValueType()
		planVal := buildResourceValue(t, typ, map[string]any{
			"id":   tftypes.UnknownValue,
			"path": "//home/queues",
		}, []map[string]any{{
			"action":           "allow",
			"subjects":         []any{"tf_consumer"},
			"permissions":      []any{"register_queue_consumer"},
			"inheritance_mode": "object_and_descendants",
			"vital":            false,
		}})

		priorDV, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, nil))
		if err != nil {
			t.Fatal(err)
		}
		planDV, err := tfprotov6.NewDynamicValue(typ, planVal)
		if err != nil {
			t.Fatal(err)
		}

		applyResp, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
			TypeName:     "ytsaurus_node_acl",
			PriorState:   &priorDV,
			PlannedState: &planDV,
		})
		if err != nil {
			t.Fatal(err)
		}
		if msg := diagErrorText(applyResp.Diagnostics); msg != "" {
			t.Fatalf("ApplyResourceChange error: %s", msg)
		}

		storedRaw := mustUnmarshalRawACL(t, client.attrs["//home/queues"]["acl"])
		if len(storedRaw) != 2 {
			t.Fatalf("expected 2 merged ACEs, got %#v", storedRaw)
		}
		if storedRaw[0]["vital"] != true || storedRaw[1]["vital"] != false {
			t.Fatalf("expected manual vital=true and managed vital=false, got %#v", storedRaw)
		}

		// Keep ID-based lookup synced with path-based write in the fake client.
		client.attrs["#"+nodeID]["acl"] = client.attrs["//home/queues"]["acl"]

		readResp, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
			TypeName:     "ytsaurus_node_acl",
			CurrentState: applyResp.NewState,
			Private:      applyResp.Private,
		})
		if err != nil {
			t.Fatal(err)
		}
		if msg := diagErrorText(readResp.Diagnostics); msg != "" {
			t.Fatalf("ReadResource error: %s", msg)
		}
		refreshed, err := readResp.NewState.Unmarshal(typ)
		if err != nil {
			t.Fatal(err)
		}
		gotMap := tfValueToGo(t, refreshed).(map[string]any)
		gotACL := gotMap["acl"].([]any)
		if len(gotACL) != 1 || gotACL[0].(map[string]any)["vital"] != false {
			t.Fatalf("expected only managed vital=false ACE in state, got %#v", gotACL)
		}
	})
}

func boolPtr(v bool) *bool { return &v }

func mustMarshalYSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := yson.MarshalFormat(v, yson.FormatText)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustUnmarshalRawACL(t *testing.T, b []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := yson.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal YSON %q: %v", string(b), err)
	}
	return out
}

func buildResourceValue(t *testing.T, typ tftypes.Type, base map[string]any, aces []map[string]any) tftypes.Value {
	t.Helper()
	objType := typ.(tftypes.Object)
	attrs := map[string]tftypes.Value{}
	for name, attrType := range objType.AttributeTypes {
		if name == "acl" && aces != nil {
			listType := attrType.(tftypes.List)
			aceObjType := listType.ElementType.(tftypes.Object)
			elems := make([]tftypes.Value, 0, len(aces))
			for _, ace := range aces {
				aceAttrs := map[string]tftypes.Value{}
				for k, vType := range aceObjType.AttributeTypes {
					raw, ok := ace[k]
					if !ok || raw == nil {
						aceAttrs[k] = tftypes.NewValue(vType, nil)
						continue
					}
					if raw == tftypes.UnknownValue {
						aceAttrs[k] = tftypes.NewValue(vType, tftypes.UnknownValue)
						continue
					}
					switch st := vType.(type) {
					case tftypes.Set:
						items := raw.([]any)
						setElems := make([]tftypes.Value, len(items))
						for i, item := range items {
							setElems[i] = tftypes.NewValue(st.ElementType, item)
						}
						aceAttrs[k] = tftypes.NewValue(st, setElems)
					default:
						aceAttrs[k] = tftypes.NewValue(vType, raw)
					}
				}
				elems = append(elems, tftypes.NewValue(aceObjType, aceAttrs))
			}
			attrs[name] = tftypes.NewValue(listType, elems)
			continue
		}
		attrs[name] = tftypes.NewValue(attrType, base[name])
	}
	return tftypes.NewValue(objType, attrs)
}

func diagErrorText(diags []*tfprotov6.Diagnostic) string {
	var parts []string
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			parts = append(parts, d.Summary+": "+d.Detail)
		}
	}
	return strings.Join(parts, "; ")
}

func tfObjectDynamicValue(t *testing.T, typ tftypes.Type, values map[string]any) *tfprotov6.DynamicValue {
	t.Helper()
	objType := typ.(tftypes.Object)
	attrs := map[string]tftypes.Value{}
	for name, attrType := range objType.AttributeTypes {
		attrs[name] = tftypes.NewValue(attrType, values[name])
	}
	dv, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(objType, attrs))
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

func tfValueToGo(t *testing.T, val tftypes.Value) any {
	t.Helper()
	if val.IsNull() || !val.IsKnown() {
		return nil
	}
	switch {
	case val.Type().Is(tftypes.String):
		var s string
		if err := val.As(&s); err != nil {
			t.Fatal(err)
		}
		return s
	case val.Type().Is(tftypes.Bool):
		var b bool
		if err := val.As(&b); err != nil {
			t.Fatal(err)
		}
		return b
	case val.Type().Is(tftypes.Number):
		var n *big.Float
		if err := val.As(&n); err != nil {
			t.Fatal(err)
		}
		if i, acc := n.Int64(); acc == big.Exact {
			return i
		}
		f, _ := n.Float64()
		return f
	}
	switch val.Type().(type) {
	case tftypes.List, tftypes.Set, tftypes.Tuple:
		var elems []tftypes.Value
		if err := val.As(&elems); err != nil {
			t.Fatal(err)
		}
		out := make([]any, len(elems))
		for i, e := range elems {
			out[i] = tfValueToGo(t, e)
		}
		return out
	case tftypes.Object, tftypes.Map:
		var fields map[string]tftypes.Value
		if err := val.As(&fields); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]any, len(fields))
		for k, v := range fields {
			out[k] = tfValueToGo(t, v)
		}
		return out
	default:
		t.Fatalf("unsupported tftypes value type %T", val.Type())
		return nil
	}
}

type resourceTestProvider struct {
	frameworkprovider.Provider
	client yt.Client
}

func (p *resourceTestProvider) Configure(_ context.Context, _ frameworkprovider.ConfigureRequest, resp *frameworkprovider.ConfigureResponse) {
	resp.ResourceData = p.client
	resp.DataSourceData = p.client
}

func newResourceTestServer(t *testing.T, client yt.Client) (tfprotov6.ProviderServer, *tfprotov6.GetProviderSchemaResponse) {
	t.Helper()
	ctx := context.Background()
	server := providerserver.NewProtocol6(&resourceTestProvider{Provider: New(), client: client})()
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if msg := diagErrorText(schemas.Diagnostics); msg != "" {
		t.Fatal(msg)
	}
	resp, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{
		Config: tfObjectDynamicValue(t, schemas.Provider.ValueType(), nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg := diagErrorText(resp.Diagnostics); msg != "" {
		t.Fatal(msg)
	}
	return server, schemas
}

type aclResourceTestClient struct {
	yt.Client
	createdID guid.GUID
	attrs     map[string]map[string][]byte
	exists    map[string]bool
}

func splitAttrPath(p ypath.YPath) (string, string) {
	s := fmt.Sprint(p)
	idx := strings.LastIndex(s, "/@")
	if idx < 0 {
		return s, ""
	}
	return s[:idx], s[idx+2:]
}

func (c *aclResourceTestClient) NodeExists(_ context.Context, p ypath.YPath, _ *yt.NodeExistsOptions) (bool, error) {
	return c.exists[fmt.Sprint(p)], nil
}

func (c *aclResourceTestClient) CreateNode(_ context.Context, _ ypath.YPath, _ yt.NodeType, opts *yt.CreateNodeOptions) (yt.NodeID, error) {
	key := "#" + c.createdID.String()
	if c.attrs[key] == nil {
		c.attrs[key] = map[string][]byte{}
	}
	if opts != nil {
		for k, v := range opts.Attributes {
			b, err := yson.MarshalFormat(v, yson.FormatText)
			if err != nil {
				return yt.NodeID{}, err
			}
			c.attrs[key][k] = b
		}
	}
	c.exists[key] = true
	return yt.NodeID(c.createdID), nil
}

func (c *aclResourceTestClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	node, attrName := splitAttrPath(p)
	data, ok := c.attrs[node][attrName]
	if !ok {
		return fmt.Errorf("missing attribute %s on %s", attrName, node)
	}
	return yson.Unmarshal(data, result)
}

func (c *aclResourceTestClient) SetNode(_ context.Context, p ypath.YPath, value any, _ *yt.SetNodeOptions) error {
	node, attrName := splitAttrPath(p)
	b, err := yson.MarshalFormat(value, yson.FormatText)
	if err != nil {
		return err
	}
	if c.attrs[node] == nil {
		c.attrs[node] = map[string][]byte{}
	}
	c.attrs[node][attrName] = b
	return nil
}
