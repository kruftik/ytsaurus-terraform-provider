package provider

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"go.ytsaurus.tech/yt/go/guid"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yson"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

func TestAccessControlObjectValidation(t *testing.T) {
	server, schemas := newResourceTestServer(t, newFakeACOClient())

	for _, tc := range []struct {
		label     string
		resource  string
		values    map[string]any
		wantValid bool
	}{
		{
			label:    "namespace valid minimal",
			resource: "ytsaurus_access_control_object_namespace",
			values:   map[string]any{"name": "queries"},
			wantValid: true,
		},
		{
			label:     "namespace empty name rejected",
			resource:  "ytsaurus_access_control_object_namespace",
			values:    map[string]any{"name": ""},
			wantValid: false,
		},
		{
			label:    "namespace invalid acl permission rejected",
			resource: "ytsaurus_access_control_object_namespace",
			values: map[string]any{
				"name": "queries",
				"acl": []map[string]any{{
					"action":      "allow",
					"subjects":    []any{"admins"},
					"permissions": []any{"bogus"},
				}},
			},
			wantValid: false,
		},
		{
			label:    "aco valid with principal_acl and acl",
			resource: "ytsaurus_access_control_object",
			values: map[string]any{
				"namespace": "queries",
				"name":      "team-analytics",
				"principal_acl": []map[string]any{{
					"action":      "allow",
					"subjects":    []any{"analytics"},
					"permissions": []any{"use", "read"},
				}},
				"acl": []map[string]any{{
					"action":      "allow",
					"subjects":    []any{"admins"},
					"permissions": []any{"administer", "remove"},
				}},
			},
			wantValid: true,
		},
		{
			label:     "aco empty namespace rejected",
			resource:  "ytsaurus_access_control_object",
			values:    map[string]any{"namespace": "", "name": "team"},
			wantValid: false,
		},
		{
			label:     "aco empty name rejected",
			resource:  "ytsaurus_access_control_object",
			values:    map[string]any{"namespace": "queries", "name": ""},
			wantValid: false,
		},
		{
			label:    "aco invalid principal_acl permission rejected",
			resource: "ytsaurus_access_control_object",
			values: map[string]any{
				"namespace": "queries",
				"name":      "team",
				"principal_acl": []map[string]any{{
					"action":      "allow",
					"subjects":    []any{"analytics"},
					"permissions": []any{"not_a_permission"},
				}},
			},
			wantValid: false,
		},
	} {
		t.Run(tc.label, func(t *testing.T) {
			typ := schemas.ResourceSchemas[tc.resource].ValueType()
			cfg := buildACOResourceValue(t, typ, tc.values)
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
			errText := dataSourceErrorText(resp.Diagnostics)
			if (errText == "") != tc.wantValid {
				t.Fatalf("wantValid=%v, diagnostics=%q", tc.wantValid, errText)
			}
		})
	}
}

func TestAccessControlObjectNamespaceLifecycle(t *testing.T) {
	ctx := context.Background()
	client := newFakeACOClient()
	server, schemas := newResourceTestServer(t, client)
	resType := "ytsaurus_access_control_object_namespace"
	typ := schemas.ResourceSchemas[resType].ValueType()

	// 1. Create namespace with unmanaged ACL and default inherit_acl=true.
	priorNull := mustDynamicValue(t, typ, tftypes.NewValue(typ, nil))
	createConfig := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, map[string]any{
		"name": "queries",
	}))
	planResp := mustPlan(t, server, resType, priorNull, createConfig)
	applyResp := mustApply(t, server, resType, priorNull, planResp.PlannedState)

	stateMap := unmarshalStateMap(t, typ, applyResp.NewState)
	id := stateMap["id"].(string)
	if id == "" || stateMap["name"] != "queries" || stateMap["inherit_acl"] != true || stateMap["acl"] != nil {
		t.Fatalf("unexpected state after create: %#v", stateMap)
	}
	if _, sentInherit := client.lastCreateAttrs["inherit_acl"]; sentInherit {
		t.Fatalf("expected inherit_acl not to be sent when true default, got %#v", client.lastCreateAttrs)
	}
	if _, sentACL := client.lastCreateAttrs["acl"]; sentACL {
		t.Fatalf("expected acl not to be sent when omitted, got %#v", client.lastCreateAttrs)
	}

	// Simulate an out-of-band remote ACL while Terraform does not manage acl.
	client.namespaces[id].ACL = []yt.ACE{{
		Action:          yt.ActionAllow,
		Subjects:        []string{"admins"},
		Permissions:     []string{yt.PermissionAdminister},
		InheritanceMode: "object_and_descendants",
	}}
	readResp := mustRead(t, server, resType, applyResp.NewState)
	readMap := unmarshalStateMap(t, typ, readResp.NewState)
	if readMap["acl"] != nil {
		t.Fatalf("expected unmanaged acl to stay nil on refresh, got %#v", readMap["acl"])
	}

	// 2. Update: start managing acl and set inherit_acl=false.
	updateConfig := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, map[string]any{
		"name":        "queries",
		"inherit_acl": false,
		"acl": []map[string]any{{
			"action":      "allow",
			"subjects":    []any{"qt-admins"},
			"permissions": []any{"administer", "modify_children"},
		}},
	}))
	updatePlan := mustPlan(t, server, resType, readResp.NewState, updateConfig)
	if len(updatePlan.RequiresReplace) != 0 {
		t.Fatalf("expected in-place update, got RequiresReplace=%v", updatePlan.RequiresReplace)
	}
	updatedResp := mustApply(t, server, resType, readResp.NewState, updatePlan.PlannedState)
	if client.namespaces[id].InheritACL == nil || *client.namespaces[id].InheritACL {
		t.Fatalf("expected remote inherit_acl=false, got %#v", client.namespaces[id].InheritACL)
	}
	if len(client.namespaces[id].ACL) != 1 || client.namespaces[id].ACL[0].Subjects[0] != "qt-admins" {
		t.Fatalf("unexpected remote acl: %#v", client.namespaces[id].ACL)
	}

	// 3. Update: explicitly clear acl = [].
	clearConfig := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, map[string]any{
		"name":        "queries",
		"inherit_acl": false,
		"acl":         []map[string]any{},
	}))
	clearPlan := mustPlan(t, server, resType, updatedResp.NewState, clearConfig)
	clearedResp := mustApply(t, server, resType, updatedResp.NewState, clearPlan.PlannedState)
	if client.namespaces[id].ACL == nil || len(client.namespaces[id].ACL) != 0 {
		t.Fatalf("expected remote acl to be empty slice, got %#v", client.namespaces[id].ACL)
	}
	// Refresh after clearing must keep empty list (not null).
	clearedRead := mustRead(t, server, resType, clearedResp.NewState)
	clearedMap := unmarshalStateMap(t, typ, clearedRead.NewState)
	if aclSlice, ok := clearedMap["acl"].([]any); !ok || len(aclSlice) != 0 {
		t.Fatalf("expected empty list in state after refresh, got %#v", clearedMap["acl"])
	}

	// 4. Plan: changing name requires replace.
	renameConfig := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, map[string]any{
		"name": "chyt",
	}))
	renamePlan := mustPlan(t, server, resType, clearedRead.NewState, renameConfig)
	if len(renamePlan.RequiresReplace) == 0 {
		t.Fatal("expected changing namespace name to require replacement")
	}

	// 5. Delete namespace.
	_ = mustApply(t, server, resType, clearedRead.NewState, priorNull)
	if _, exists := client.namespaces[id]; exists {
		t.Fatalf("expected namespace %s to be deleted", id)
	}
	if !slices.Contains(client.removed, fakeRemoveCall{path: "//sys/access_control_object_namespaces/queries", recursive: true}) {
		t.Fatalf("expected recursive removal by namespace path, got %+v", client.removed)
	}

	// 6. Read when already deleted removes resource from state.
	missingRead := mustRead(t, server, resType, clearedRead.NewState)
	val, err := missingRead.NewState.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	if !val.IsNull() {
		t.Fatalf("expected null state when namespace was deleted remotely, got %v", val)
	}

	// 7. Delete when already deleted is a no-op.
	_ = mustApply(t, server, resType, clearedRead.NewState, priorNull)
	_ = ctx
}

func TestAccessControlObjectLifecycle(t *testing.T) {
	client := newFakeACOClient()
	nsID := client.seedNamespace("queries", nil, true)
	_ = nsID

	server, schemas := newResourceTestServer(t, client)
	resType := "ytsaurus_access_control_object"
	typ := schemas.ResourceSchemas[resType].ValueType()
	priorNull := mustDynamicValue(t, typ, tftypes.NewValue(typ, nil))

	// 1. Create ACO with principal_acl only; simulate YT auto-populating creator @acl.
	client.autoCreatorACL = []yt.ACE{{
		Action:          yt.ActionAllow,
		Subjects:        []string{"robot-tf"},
		Permissions:     []string{yt.PermissionAdminister, yt.PermissionRemove},
		InheritanceMode: "object_and_descendants",
	}}
	createConfig := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, map[string]any{
		"namespace": "queries",
		"name":      "team-analytics",
		"principal_acl": []map[string]any{{
			"action":      "allow",
			"subjects":    []any{"analytics"},
			"permissions": []any{"use", "read"},
		}},
	}))
	planResp := mustPlan(t, server, resType, priorNull, createConfig)
	applyResp := mustApply(t, server, resType, priorNull, planResp.PlannedState)

	stateMap := unmarshalStateMap(t, typ, applyResp.NewState)
	id := stateMap["id"].(string)
	if id == "" || stateMap["name"] != "team-analytics" || stateMap["namespace"] != "queries" || stateMap["acl"] != nil {
		t.Fatalf("unexpected state after create: %#v", stateMap)
	}
	if len(client.objects[id].PrincipalACL) != 1 {
		t.Fatalf("expected 1 remote principal_acl entry, got %#v", client.objects[id].PrincipalACL)
	}

	// Refresh must keep unmanaged acl=nil despite remote autoCreatorACL and preserve principal_acl.
	readResp := mustRead(t, server, resType, applyResp.NewState)
	readMap := unmarshalStateMap(t, typ, readResp.NewState)
	if readMap["acl"] != nil {
		t.Fatalf("expected unmanaged acl to stay nil on refresh, got %#v", readMap["acl"])
	}
	if entries := readMap["principal_acl"].([]any); len(entries) != 1 {
		t.Fatalf("expected 1 principal_acl entry on refresh, got %#v", entries)
	}

	// 2. Update principal_acl + start managing acl + inherit_acl=false.
	updateConfig := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, map[string]any{
		"namespace":   "queries",
		"name":        "team-analytics",
		"inherit_acl": false,
		"principal_acl": []map[string]any{
			{
				"action":      "allow",
				"subjects":    []any{"analytics"},
				"permissions": []any{"use", "read"},
			},
			{
				"action":      "allow",
				"subjects":    []any{"leads"},
				"permissions": []any{"administer"},
			},
		},
		"acl": []map[string]any{{
			"action":      "allow",
			"subjects":    []any{"admins"},
			"permissions": []any{"administer", "remove"},
		}},
	}))
	updatePlan := mustPlan(t, server, resType, readResp.NewState, updateConfig)
	if len(updatePlan.RequiresReplace) != 0 {
		t.Fatalf("expected in-place update, got RequiresReplace=%v", updatePlan.RequiresReplace)
	}
	updatedResp := mustApply(t, server, resType, readResp.NewState, updatePlan.PlannedState)
	if len(client.objects[id].PrincipalACL) != 2 {
		t.Fatalf("expected 2 remote principal_acl entries, got %#v", client.objects[id].PrincipalACL)
	}
	if len(client.objects[id].ACL) != 1 || client.objects[id].ACL[0].Subjects[0] != "admins" {
		t.Fatalf("expected updated remote acl, got %#v", client.objects[id].ACL)
	}
	if client.objects[id].InheritACL == nil || *client.objects[id].InheritACL {
		t.Fatalf("expected inherit_acl=false remotely, got %#v", client.objects[id].InheritACL)
	}

	// 3. Dropping acl from config leaves remote @acl untouched, while principal_acl = [] clears @principal_acl.
	prevRemoteACL := slices.Clone(client.objects[id].ACL)
	dropACLConfig := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, map[string]any{
		"namespace":     "queries",
		"name":          "team-analytics",
		"inherit_acl":   false,
		"principal_acl": []map[string]any{},
	}))
	dropPlan := mustPlan(t, server, resType, updatedResp.NewState, dropACLConfig)
	droppedResp := mustApply(t, server, resType, updatedResp.NewState, dropPlan.PlannedState)
	if !reflect.DeepEqual(client.objects[id].ACL, prevRemoteACL) {
		t.Fatalf("expected dropping acl to leave remote @acl untouched, got %#v", client.objects[id].ACL)
	}
	if client.objects[id].PrincipalACL == nil || len(client.objects[id].PrincipalACL) != 0 {
		t.Fatalf("expected empty remote principal_acl, got %#v", client.objects[id].PrincipalACL)
	}

	// 4. Changing name or namespace requires replacement.
	for _, change := range []map[string]any{
		{"namespace": "queries", "name": "renamed"},
		{"namespace": "chyt", "name": "team-analytics"},
	} {
		cfg := mustDynamicValue(t, typ, buildACOResourceValue(t, typ, change))
		plan := mustPlan(t, server, resType, droppedResp.NewState, cfg)
		if len(plan.RequiresReplace) == 0 {
			t.Fatalf("expected RequiresReplace for change %#v", change)
		}
	}

	// 5. Delete ACO.
	_ = mustApply(t, server, resType, droppedResp.NewState, priorNull)
	if _, exists := client.objects[id]; exists {
		t.Fatalf("expected ACO %s to be deleted", id)
	}
	if !slices.Contains(client.removed, fakeRemoveCall{path: "//sys/access_control_object_namespaces/queries/team-analytics", recursive: true}) {
		t.Fatalf("expected recursive removal by ACO path, got %+v", client.removed)
	}
}

func TestAccessControlObjectImports(t *testing.T) {
	ctx := context.Background()
	client := newFakeACOClient()
	nsACL := []yt.ACE{{
		Action:          yt.ActionAllow,
		Subjects:        []string{"admins"},
		Permissions:     []string{yt.PermissionAdminister},
		InheritanceMode: "object_and_descendants",
	}}
	nsID := client.seedNamespace("queries", nsACL, false)

	principalACL := []yt.ACE{{
		Action:          yt.ActionAllow,
		Subjects:        []string{"everyone"},
		Permissions:     []string{yt.PermissionUse, yt.PermissionRead},
		InheritanceMode: "object_and_descendants",
	}}
	acoID := client.seedObject("queries", "everyone-share", nil, principalACL, true)

	server, schemas := newResourceTestServer(t, client)

	for _, importID := range []string{"queries", "#" + nsID} {
		t.Run("namespace/"+importID, func(t *testing.T) {
			resType := "ytsaurus_access_control_object_namespace"
			typ := schemas.ResourceSchemas[resType].ValueType()
			impResp, err := server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{
				TypeName: resType,
				ID:       importID,
			})
			if err != nil {
				t.Fatal(err)
			}
			if msg := dataSourceErrorText(impResp.Diagnostics); msg != "" {
				t.Fatalf("ImportResourceState error: %s", msg)
			}
			readResp := mustRead(t, server, resType, impResp.ImportedResources[0].State)
			got := unmarshalStateMap(t, typ, readResp.NewState)
			if got["id"] != nsID || got["name"] != "queries" || got["inherit_acl"] != false {
				t.Fatalf("unexpected imported namespace state: %#v", got)
			}
			if entries := got["acl"].([]any); len(entries) != 1 {
				t.Fatalf("expected 1 imported namespace ACE, got %#v", entries)
			}
		})
	}

	for _, importID := range []string{"queries/everyone-share", "#" + acoID} {
		t.Run("object/"+importID, func(t *testing.T) {
			resType := "ytsaurus_access_control_object"
			typ := schemas.ResourceSchemas[resType].ValueType()
			impResp, err := server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{
				TypeName: resType,
				ID:       importID,
			})
			if err != nil {
				t.Fatal(err)
			}
			if msg := dataSourceErrorText(impResp.Diagnostics); msg != "" {
				t.Fatalf("ImportResourceState error: %s", msg)
			}
			readResp := mustRead(t, server, resType, impResp.ImportedResources[0].State)
			got := unmarshalStateMap(t, typ, readResp.NewState)
			if got["id"] != acoID || got["namespace"] != "queries" || got["name"] != "everyone-share" || got["inherit_acl"] != true {
				t.Fatalf("unexpected imported ACO state: %#v", got)
			}
			if got["acl"] != nil {
				t.Fatalf("expected empty remote acl to import as nil, got %#v", got["acl"])
			}
			if entries := got["principal_acl"].([]any); len(entries) != 1 {
				t.Fatalf("expected 1 imported principal_acl entry, got %#v", entries)
			}
		})
	}
}

func TestAccessControlObjectDataSources(t *testing.T) {
	t.Run("access_control_object lookups and ACLs", func(t *testing.T) {
		for _, tc := range []struct {
			label      string
			config     map[string]any
			lookupPath string
			wantID     string
			namespace  string
			name       string
			payload    string
			wantInh    bool
			wantPCount int
			wantACount int
		}{
			{
				label:      "by namespace and name with principal_acl and empty acl",
				config:     map[string]any{"namespace": "queries", "name": "team-analytics"},
				lookupPath: "//sys/access_control_object_namespaces/queries/team-analytics/@",
				wantID:     "1-2-3-4",
				namespace:  "queries",
				name:       "team-analytics",
				payload: `{id="1-2-3-4";name="team-analytics";namespace="queries";inherit_acl=%false;acl=[];principal_acl=[` +
					`{action="allow";subjects=["analytics"];permissions=["use";"read"];inheritance_mode="object_and_descendants"};` +
					`{action="allow";subjects=["consumer_sa"];permissions=["register_queue_consumer"];inheritance_mode="object_only";vital=%true}` +
					`]}`,
				wantInh:    false,
				wantPCount: 2,
				wantACount: 0,
			},
			{
				label:      "escaped namespace and name",
				config:     map[string]any{"namespace": `ns/1@`, "name": `team/ops@*`},
				lookupPath: `//sys/access_control_object_namespaces/ns\/1\@/team\/ops\@\*/@`,
				wantID:     "2-3-4-5",
				namespace:  `ns/1@`,
				name:       `team/ops@*`,
				payload:    `{id="2-3-4-5";name="team/ops@*";namespace="ns/1@";acl=[];principal_acl=[]}`,
				wantInh:    true,
				wantPCount: 0,
				wantACount: 0,
			},
			{
				label:      "by bare ID",
				config:     map[string]any{"id": "1-2-3-4"},
				lookupPath: "#1-2-3-4/@",
				wantID:     "1-2-3-4",
				namespace:  "chyt",
				name:       "ch_public",
				payload: `{id="1-2-3-4";name="ch_public";namespace="chyt";inherit_acl=%true;` +
					`acl=[{action="allow";subjects=["admins"];permissions=["administer"];inheritance_mode="object_and_descendants"}];` +
					`principal_acl=[{action="allow";subjects=["everyone"];permissions=["use"];inheritance_mode="object_and_descendants"}]}`,
				wantInh:    true,
				wantPCount: 1,
				wantACount: 1,
			},
			{
				label:      "by prefixed ID preserves hash",
				config:     map[string]any{"id": "#1-2-3-4"},
				lookupPath: "#1-2-3-4/@",
				wantID:     "#1-2-3-4",
				namespace:  "queries",
				name:       "nobody",
				payload:    `{id="1-2-3-4";name="nobody";namespace="queries";inherit_acl=%true;acl=[];principal_acl=[]}`,
				wantInh:    true,
				wantPCount: 0,
				wantACount: 0,
			},
		} {
			t.Run(tc.label, func(t *testing.T) {
				client := &dataSourceTestClient{responses: map[string]string{tc.lookupPath: tc.payload}}
				state := readDataSource(t, "ytsaurus_access_control_object", tc.config, client)
				checkDataSourceFields(t, state, map[string]any{
					"id":          tc.wantID,
					"namespace":   tc.namespace,
					"name":        tc.name,
					"inherit_acl": tc.wantInh,
				})
				pACL, ok := state["principal_acl"].([]any)
				if !ok || len(pACL) != tc.wantPCount {
					t.Fatalf("principal_acl = %#v, want slice of len %d", state["principal_acl"], tc.wantPCount)
				}
				objACL, ok := state["acl"].([]any)
				if !ok || len(objACL) != tc.wantACount {
					t.Fatalf("acl = %#v, want slice of len %d", state["acl"], tc.wantACount)
				}
				if tc.wantPCount == 2 {
					if pACL[0].(map[string]any)["vital"] != nil || pACL[1].(map[string]any)["vital"] != true {
						t.Fatalf("unexpected vital values in principal_acl: %#v", pACL)
					}
				}
				if !slices.Equal(client.paths, []string{tc.lookupPath}) {
					t.Fatalf("lookup paths = %v, want [%s]", client.paths, tc.lookupPath)
				}
			})
		}
	})

	t.Run("namespace empty acl returns empty list and default inherit_acl", func(t *testing.T) {
		client := &dataSourceTestClient{responses: map[string]string{
			"//sys/access_control_object_namespaces/queries/@": `{id="9-8-7-6";name="queries";acl=[]}`,
		}}
		state := readDataSource(t, "ytsaurus_access_control_object_namespace", map[string]any{"name": "queries"}, client)
		checkDataSourceFields(t, state, map[string]any{
			"id":          "9-8-7-6",
			"name":        "queries",
			"inherit_acl": true,
		})
		entries, ok := state["acl"].([]any)
		if !ok || len(entries) != 0 {
			t.Fatalf("expected non-nil empty acl list, got %#v", state["acl"])
		}
	})
}

func mustDynamicValue(t *testing.T, typ tftypes.Type, v tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	dv, err := tfprotov6.NewDynamicValue(typ, v)
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

func mustPlan(t *testing.T, server tfprotov6.ProviderServer, resType string, prior, config *tfprotov6.DynamicValue) *tfprotov6.PlanResourceChangeResponse {
	t.Helper()
	resp, err := server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         resType,
		PriorState:       prior,
		ProposedNewState: config,
		Config:           config,
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg := dataSourceErrorText(resp.Diagnostics); msg != "" {
		t.Fatalf("PlanResourceChange error: %s", msg)
	}
	return resp
}

func mustApply(t *testing.T, server tfprotov6.ProviderServer, resType string, prior, planned *tfprotov6.DynamicValue) *tfprotov6.ApplyResourceChangeResponse {
	t.Helper()
	resp, err := server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     resType,
		PriorState:   prior,
		PlannedState: planned,
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg := dataSourceErrorText(resp.Diagnostics); msg != "" {
		t.Fatalf("ApplyResourceChange error: %s", msg)
	}
	return resp
}

func mustRead(t *testing.T, server tfprotov6.ProviderServer, resType string, current *tfprotov6.DynamicValue) *tfprotov6.ReadResourceResponse {
	t.Helper()
	resp, err := server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
		TypeName:     resType,
		CurrentState: current,
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg := dataSourceErrorText(resp.Diagnostics); msg != "" {
		t.Fatalf("ReadResource error: %s", msg)
	}
	return resp
}

func unmarshalStateMap(t *testing.T, typ tftypes.Type, dv *tfprotov6.DynamicValue) map[string]any {
	t.Helper()
	val, err := dv.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	goVal, err := dynamic.ToGo(val)
	if err != nil {
		t.Fatal(err)
	}
	return goVal.(map[string]any)
}

func buildACOResourceValue(t *testing.T, typ tftypes.Type, values map[string]any) tftypes.Value {
	t.Helper()
	objType := typ.(tftypes.Object)
	attrs := map[string]tftypes.Value{}
	for name, attrType := range objType.AttributeTypes {
		raw, ok := values[name]
		if !ok || raw == nil {
			attrs[name] = tftypes.NewValue(attrType, nil)
			continue
		}
		if listType, isList := attrType.(tftypes.List); isList {
			aces := raw.([]map[string]any)
			aceObjType := listType.ElementType.(tftypes.Object)
			elems := make([]tftypes.Value, 0, len(aces))
			for _, ace := range aces {
				aceAttrs := map[string]tftypes.Value{}
				for k, vType := range aceObjType.AttributeTypes {
					aceRaw, exists := ace[k]
					if !exists || aceRaw == nil {
						aceAttrs[k] = tftypes.NewValue(vType, nil)
						continue
					}
					if st, isSet := vType.(tftypes.Set); isSet {
						items := aceRaw.([]any)
						setElems := make([]tftypes.Value, len(items))
						for i, item := range items {
							setElems[i] = tftypes.NewValue(st.ElementType, item)
						}
						aceAttrs[k] = tftypes.NewValue(st, setElems)
					} else {
						aceAttrs[k] = tftypes.NewValue(vType, aceRaw)
					}
				}
				elems = append(elems, tftypes.NewValue(aceObjType, aceAttrs))
			}
			attrs[name] = tftypes.NewValue(listType, elems)
			continue
		}
		attrs[name] = tftypes.NewValue(attrType, raw)
	}
	return tftypes.NewValue(objType, attrs)
}

type fakeNamespaceRecord struct {
	ID         string   `yson:"id"`
	Name       string   `yson:"name"`
	ACL        []yt.ACE `yson:"acl"`
	InheritACL *bool    `yson:"inherit_acl"`
}

type fakeACORecord struct {
	ID           string   `yson:"id"`
	Name         string   `yson:"name"`
	Namespace    string   `yson:"namespace"`
	ACL          []yt.ACE `yson:"acl"`
	PrincipalACL []yt.ACE `yson:"principal_acl"`
	InheritACL   *bool    `yson:"inherit_acl"`
}

type fakeRemoveCall struct {
	path      string
	recursive bool
	force     bool
}

type fakeACOClient struct {
	yt.Client
	namespaces      map[string]*fakeNamespaceRecord
	objects         map[string]*fakeACORecord
	autoCreatorACL  []yt.ACE
	lastCreateAttrs map[string]any
	removed         []fakeRemoveCall
}

func newFakeACOClient() *fakeACOClient {
	return &fakeACOClient{
		namespaces: map[string]*fakeNamespaceRecord{},
		objects:    map[string]*fakeACORecord{},
	}
}

func (c *fakeACOClient) seedNamespace(name string, aclEntries []yt.ACE, inheritACL bool) string {
	id := guid.New().String()
	c.namespaces[id] = &fakeNamespaceRecord{
		ID:         id,
		Name:       name,
		ACL:        aclEntries,
		InheritACL: boolPtr(inheritACL),
	}
	return id
}

func (c *fakeACOClient) seedObject(namespace, name string, aclEntries, principalACL []yt.ACE, inheritACL bool) string {
	id := guid.New().String()
	c.objects[id] = &fakeACORecord{
		ID:           id,
		Name:         name,
		Namespace:    namespace,
		ACL:          aclEntries,
		PrincipalACL: principalACL,
		InheritACL:   boolPtr(inheritACL),
	}
	return id
}

func (c *fakeACOClient) CreateObject(_ context.Context, typ yt.NodeType, opts *yt.CreateObjectOptions) (yt.NodeID, error) {
	id := guid.New()
	c.lastCreateAttrs = map[string]any{}
	if opts != nil {
		for k, v := range opts.Attributes {
			c.lastCreateAttrs[k] = v
		}
	}

	inherit := true
	if raw, ok := c.lastCreateAttrs["inherit_acl"]; ok {
		inherit = raw.(bool)
	}

	switch typ {
	case yt.NodeAccessControlObjectNamespace:
		name := c.lastCreateAttrs["name"].(string)
		aclEntries := []yt.ACE{}
		if raw, ok := c.lastCreateAttrs["acl"]; ok && raw != nil {
			aclEntries = raw.([]yt.ACE)
		}
		c.namespaces[id.String()] = &fakeNamespaceRecord{
			ID:         id.String(),
			Name:       name,
			ACL:        aclEntries,
			InheritACL: boolPtr(inherit),
		}
		return yt.NodeID(id), nil

	case yt.NodeAccessControlObject:
		name := c.lastCreateAttrs["name"].(string)
		ns := c.lastCreateAttrs["namespace"].(string)
		aclEntries := slices.Clone(c.autoCreatorACL)
		if raw, ok := c.lastCreateAttrs["acl"]; ok && raw != nil {
			aclEntries = raw.([]yt.ACE)
		}
		principalACL := []yt.ACE{}
		if raw, ok := c.lastCreateAttrs["principal_acl"]; ok && raw != nil {
			principalACL = raw.([]yt.ACE)
		}
		c.objects[id.String()] = &fakeACORecord{
			ID:           id.String(),
			Name:         name,
			Namespace:    ns,
			ACL:          aclEntries,
			PrincipalACL: principalACL,
			InheritACL:   boolPtr(inherit),
		}
		return yt.NodeID(id), nil
	default:
		return yt.NodeID{}, fmt.Errorf("unexpected CreateObject type %q", typ)
	}
}

func (c *fakeACOClient) NodeExists(_ context.Context, p ypath.YPath, _ *yt.NodeExistsOptions) (bool, error) {
	s := fmt.Sprint(p)
	if strings.HasPrefix(s, "#") {
		id := strings.TrimPrefix(s, "#")
		_, isNS := c.namespaces[id]
		_, isObj := c.objects[id]
		return isNS || isObj, nil
	}
	return false, fmt.Errorf("unexpected NodeExists path %q", s)
}

func (c *fakeACOClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	s := fmt.Sprint(p)
	if strings.HasPrefix(s, "#") && strings.HasSuffix(s, "/@") {
		id := strings.TrimSuffix(strings.TrimPrefix(s, "#"), "/@")
		if ns, ok := c.namespaces[id]; ok {
			b, err := yson.MarshalFormat(ns, yson.FormatText)
			if err != nil {
				return err
			}
			return yson.Unmarshal(b, result)
		}
		if obj, ok := c.objects[id]; ok {
			b, err := yson.MarshalFormat(obj, yson.FormatText)
			if err != nil {
				return err
			}
			return yson.Unmarshal(b, result)
		}
		return fmt.Errorf("object %q not found", id)
	}

	if strings.HasPrefix(s, "//sys/access_control_object_namespaces/") && strings.HasSuffix(s, "/@id") {
		rel := strings.TrimSuffix(strings.TrimPrefix(s, "//sys/access_control_object_namespaces/"), "/@id")
		if nsName, objName, hasObj := strings.Cut(rel, "/"); hasObj {
			for id, obj := range c.objects {
				if obj.Namespace == nsName && obj.Name == objName {
					*(result.(*string)) = id
					return nil
				}
			}
			return fmt.Errorf("object %q not found", rel)
		}
		for id, ns := range c.namespaces {
			if ns.Name == rel {
				*(result.(*string)) = id
				return nil
			}
		}
		return fmt.Errorf("namespace %q not found", rel)
	}

	return fmt.Errorf("unexpected GetNode path %q", s)
}

func (c *fakeACOClient) SetNode(_ context.Context, p ypath.YPath, value any, _ *yt.SetNodeOptions) error {
	node, attrName := splitAttrPath(p)
	id := strings.TrimPrefix(node, "#")
	if ns, ok := c.namespaces[id]; ok {
		switch attrName {
		case "acl":
			ns.ACL = value.([]yt.ACE)
		case "inherit_acl":
			ns.InheritACL = boolPtr(value.(bool))
		default:
			return fmt.Errorf("unsupported namespace attr %q", attrName)
		}
		return nil
	}
	if obj, ok := c.objects[id]; ok {
		switch attrName {
		case "acl":
			obj.ACL = value.([]yt.ACE)
		case "principal_acl":
			obj.PrincipalACL = value.([]yt.ACE)
		case "inherit_acl":
			obj.InheritACL = boolPtr(value.(bool))
		default:
			return fmt.Errorf("unsupported object attr %q", attrName)
		}
		return nil
	}
	return fmt.Errorf("object %q not found", id)
}

func (c *fakeACOClient) RemoveNode(_ context.Context, p ypath.YPath, opts *yt.RemoveNodeOptions) error {
	s := fmt.Sprint(p)
	recursive := opts != nil && opts.Recursive
	force := opts != nil && opts.Force
	c.removed = append(c.removed, fakeRemoveCall{path: s, recursive: recursive, force: force})
	if !strings.HasPrefix(s, "//sys/access_control_object_namespaces/") {
		return fmt.Errorf("unexpected RemoveNode path %q", s)
	}
	rel := strings.TrimPrefix(s, "//sys/access_control_object_namespaces/")
	if nsName, objName, hasObj := strings.Cut(rel, "/"); hasObj {
		for id, obj := range c.objects {
			if obj.Namespace == nsName && obj.Name == objName {
				// Mirror YTsaurus: an ACO always has a virtual "principal" child node.
				if !recursive {
					return fmt.Errorf("Cannot remove non-empty composite node %q", s)
				}
				delete(c.objects, id)
				return nil
			}
		}
		return fmt.Errorf("object %q not found", s)
	}
	for id, ns := range c.namespaces {
		if ns.Name == rel {
			// Mirror YTsaurus: non-recursive removal on an empty namespace is a no-op.
			if !recursive {
				return nil
			}
			delete(c.namespaces, id)
			return nil
		}
	}
	return fmt.Errorf("namespace %q not found", s)
}
