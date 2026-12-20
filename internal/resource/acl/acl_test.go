package acl

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.ytsaurus.tech/yt/go/yson"
	"go.ytsaurus.tech/yt/go/yt"
)

func boolPtr(v bool) *bool {
	return &v
}

func TestACLRoundTripVitalAndRegisterQueueConsumer(t *testing.T) {
	ctx := context.Background()

	input := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: InheritanceModeObjectAndDescendants,
		},
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"vital_consumer"},
			Permissions:     []string{yt.PermissionRegisterQueueConsumer},
			InheritanceMode: InheritanceModeObjectAndDescendants,
			Vital:           boolPtr(true),
		},
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"non_vital_consumer"},
			Permissions:     []string{yt.PermissionRegisterQueueConsumer},
			InheritanceMode: InheritanceModeObjectOnly,
			Vital:           boolPtr(false),
		},
	}

	t.Run("ToACLModel and ToYTsaurusACL", func(t *testing.T) {
		model := ToACLModel(input)
		if len(model) != 3 {
			t.Fatalf("expected 3 ACEs, got %d", len(model))
		}
		if !model[0].Vital.IsNull() {
			t.Fatalf("expected nil Vital to become BoolNull, got %v", model[0].Vital)
		}
		if model[1].Vital.IsNull() || !model[1].Vital.ValueBool() {
			t.Fatalf("expected Vital=true, got %v", model[1].Vital)
		}
		if model[2].Vital.IsNull() || model[2].Vital.ValueBool() {
			t.Fatalf("expected Vital=false, got %v", model[2].Vital)
		}

		got, diags := ToYTsaurusACL(model)
		if diags.HasError() {
			t.Fatalf("unexpected diagnostics: %v", diags)
		}
		assertACLWithVital(t, got, input)
	})

	t.Run("FlattenACL and ExpandACL", func(t *testing.T) {
		aclList, diags := FlattenACL(ctx, input)
		if diags.HasError() {
			t.Fatalf("FlattenACL diagnostics: %v", diags)
		}

		got, diags := ExpandACL(ctx, aclList)
		if diags.HasError() {
			t.Fatalf("ExpandACL diagnostics: %v", diags)
		}
		assertACLWithVital(t, got, input)
	})

	t.Run("YSON wire encoding", func(t *testing.T) {
		encoded, err := yson.MarshalFormat(input, yson.FormatText)
		if err != nil {
			t.Fatalf("yson marshal failed: %v", err)
		}

		var raw []map[string]any
		if err := yson.Unmarshal(encoded, &raw); err != nil {
			t.Fatalf("yson unmarshal to raw map failed: %v", err)
		}
		if len(raw) != 3 {
			t.Fatalf("expected 3 raw ACE maps, got %d", len(raw))
		}
		if _, exists := raw[0]["vital"]; exists {
			t.Fatalf("expected vital to be omitted when nil, got %v", raw[0])
		}
		if v, ok := raw[1]["vital"].(bool); !ok || !v {
			t.Fatalf("expected vital=true in YSON, got %#v", raw[1]["vital"])
		}
		if v, ok := raw[2]["vital"].(bool); !ok || v {
			t.Fatalf("expected vital=false in YSON, got %#v", raw[2]["vital"])
		}

		var decoded []yt.ACE
		if err := yson.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("yson unmarshal to []yt.ACE failed: %v", err)
		}
		assertACLWithVital(t, decoded, input)
	})
}

func TestUnknownVitalConvertsToNil(t *testing.T) {
	ctx := context.Background()

	subjects, diags := types.SetValueFrom(ctx, types.StringType, []string{"consumer"})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	permissions, diags := types.SetValueFrom(ctx, types.StringType, []string{yt.PermissionRegisterQueueConsumer})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	model := ACLModel{
		{
			Action:          types.StringValue(string(yt.ActionAllow)),
			Subjects:        subjects,
			Permissions:     permissions,
			InheritanceMode: types.StringValue(InheritanceModeObjectAndDescendants),
			Vital:           types.BoolUnknown(),
		},
	}

	ytACL, diags := ToYTsaurusACL(model)
	if diags.HasError() {
		t.Fatalf("ToYTsaurusACL diagnostics: %v", diags)
	}
	if len(ytACL) != 1 || ytACL[0].Vital != nil {
		t.Fatalf("expected unknown Vital to convert to nil, got %#v", ytACL)
	}

	attrTypes := map[string]attr.Type{
		"action":           types.StringType,
		"subjects":         types.SetType{ElemType: types.StringType},
		"permissions":      types.SetType{ElemType: types.StringType},
		"inheritance_mode": types.StringType,
		"vital":            types.BoolType,
	}
	aclList, diags := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: attrTypes}, model)
	if diags.HasError() {
		t.Fatalf("ListValueFrom diagnostics: %v", diags)
	}

	expanded, diags := ExpandACL(ctx, aclList)
	if diags.HasError() {
		t.Fatalf("ExpandACL diagnostics: %v", diags)
	}
	if len(expanded) != 1 || expanded[0].Vital != nil {
		t.Fatalf("expected unknown Vital in ExpandACL to convert to nil, got %#v", expanded)
	}
}

func TestACLSchemaVitalAttributeDefinition(t *testing.T) {
	vitalAttr, ok := ACLSchema.Attributes["vital"].(schema.BoolAttribute)
	if !ok {
		t.Fatalf("expected resource ACLSchema to contain BoolAttribute 'vital', got %T", ACLSchema.Attributes["vital"])
	}
	if !vitalAttr.Optional || vitalAttr.Required || vitalAttr.Computed {
		t.Fatalf("expected vital to be Optional-only, got required=%v optional=%v computed=%v",
			vitalAttr.Required, vitalAttr.Optional, vitalAttr.Computed)
	}

	dsVitalAttr, ok := DataSourceACLSchema.Attributes["vital"].(datasourceschema.BoolAttribute)
	if !ok {
		t.Fatalf("expected DataSourceACLSchema to contain BoolAttribute 'vital', got %T", DataSourceACLSchema.Attributes["vital"])
	}
	if !dsVitalAttr.Computed {
		t.Fatalf("expected data source vital attribute to be Computed")
	}
}

func TestACEVitalValidator(t *testing.T) {
	ctx := context.Background()
	v := aceVitalValidator{}
	subjects := types.SetValueMust(types.StringType, []attr.Value{types.StringValue("users")})

	makeACEObj := func(perms types.Set, vital types.Bool) types.Object {
		return types.ObjectValueMust(ACEAttrTypes, map[string]attr.Value{
			"action":           types.StringValue(string(yt.ActionAllow)),
			"subjects":         subjects,
			"permissions":      perms,
			"inheritance_mode": types.StringValue(InheritanceModeObjectAndDescendants),
			"vital":            vital,
		})
	}
	permSet := func(vals ...attr.Value) types.Set {
		return types.SetValueMust(types.StringType, vals)
	}

	for _, tc := range []struct {
		name        string
		obj         types.Object
		wantErrPart string
	}{
		{
			name: "normal permissions without vital",
			obj:  makeACEObj(permSet(types.StringValue(yt.PermissionRead), types.StringValue(yt.PermissionWrite)), types.BoolNull()),
		},
		{
			name: "register_queue_consumer with vital true",
			obj:  makeACEObj(permSet(types.StringValue(yt.PermissionRegisterQueueConsumer)), types.BoolValue(true)),
		},
		{
			name: "register_queue_consumer with vital false",
			obj:  makeACEObj(permSet(types.StringValue(yt.PermissionRegisterQueueConsumer)), types.BoolValue(false)),
		},
		{
			name:        "register_queue_consumer without vital",
			obj:         makeACEObj(permSet(types.StringValue(yt.PermissionRegisterQueueConsumer)), types.BoolNull()),
			wantErrPart: `Attribute "vital" must be specified`,
		},
		{
			name:        "register_queue_consumer combined with read and vital true",
			obj:         makeACEObj(permSet(types.StringValue(yt.PermissionRegisterQueueConsumer), types.StringValue(yt.PermissionRead)), types.BoolValue(true)),
			wantErrPart: `cannot be combined with other permissions`,
		},
		{
			name:        "register_queue_consumer combined with read without vital",
			obj:         makeACEObj(permSet(types.StringValue(yt.PermissionRegisterQueueConsumer), types.StringValue(yt.PermissionRead)), types.BoolNull()),
			wantErrPart: `cannot be combined with other permissions`,
		},
		{
			name:        "vital true without register_queue_consumer",
			obj:         makeACEObj(permSet(types.StringValue(yt.PermissionRead)), types.BoolValue(true)),
			wantErrPart: `can only be specified when permissions is ["register_queue_consumer"]`,
		},
		{
			name:        "vital false without register_queue_consumer",
			obj:         makeACEObj(permSet(types.StringValue(yt.PermissionRead)), types.BoolValue(false)),
			wantErrPart: `can only be specified when permissions is ["register_queue_consumer"]`,
		},
		{
			name:        "vital true with empty permissions",
			obj:         makeACEObj(permSet(), types.BoolValue(true)),
			wantErrPart: `can only be specified when permissions is ["register_queue_consumer"]`,
		},
		{
			name:        "vital true with unknown element and read",
			obj:         makeACEObj(permSet(types.StringUnknown(), types.StringValue(yt.PermissionRead)), types.BoolValue(true)),
			wantErrPart: `can only be specified when permissions is ["register_queue_consumer"]`,
		},
		{
			name: "register_queue_consumer with unknown vital deferred",
			obj:  makeACEObj(permSet(types.StringValue(yt.PermissionRegisterQueueConsumer)), types.BoolUnknown()),
		},
		{
			name: "read with unknown vital deferred",
			obj:  makeACEObj(permSet(types.StringValue(yt.PermissionRead)), types.BoolUnknown()),
		},
		{
			name: "unknown permission element with vital true deferred",
			obj:  makeACEObj(permSet(types.StringUnknown()), types.BoolValue(true)),
		},
		{
			name: "unknown permissions set with vital true deferred",
			obj:  makeACEObj(types.SetUnknown(types.StringType), types.BoolValue(true)),
		},
		{
			name: "null ACE object skipped",
			obj:  types.ObjectNull(ACEAttrTypes),
		},
		{
			name: "unknown ACE object skipped",
			obj:  types.ObjectUnknown(ACEAttrTypes),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resp validator.ObjectResponse
			v.ValidateObject(ctx, validator.ObjectRequest{
				Path:        path.Root("acl").AtListIndex(0),
				ConfigValue: tc.obj,
			}, &resp)

			if tc.wantErrPart == "" {
				if resp.Diagnostics.HasError() {
					t.Fatalf("expected no error, got %v", resp.Diagnostics)
				}
				return
			}
			if !resp.Diagnostics.HasError() {
				t.Fatalf("expected error containing %q, got none", tc.wantErrPart)
			}
			var combined []string
			for _, d := range resp.Diagnostics.Errors() {
				combined = append(combined, d.Summary()+": "+d.Detail())
			}
			if !strings.Contains(strings.Join(combined, "\n"), tc.wantErrPart) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErrPart, combined)
			}
		})
	}
}

func assertACLWithVital(t *testing.T, actual, expected []yt.ACE) {
	t.Helper()
	if len(actual) != len(expected) {
		t.Fatalf("unexpected ACL length:\nactual:   %#v\nexpected: %#v", actual, expected)
	}
	for i := range expected {
		a, b := actual[i], expected[i]
		aSubjects, bSubjects := slices.Clone(a.Subjects), slices.Clone(b.Subjects)
		slices.Sort(aSubjects)
		slices.Sort(bSubjects)
		aPerms, bPerms := slices.Clone(a.Permissions), slices.Clone(b.Permissions)
		slices.Sort(aPerms)
		slices.Sort(bPerms)
		if a.Action != b.Action ||
			a.InheritanceMode != b.InheritanceMode ||
			!slices.Equal(aSubjects, bSubjects) ||
			!slices.Equal(aPerms, bPerms) {
			t.Fatalf("unexpected ACL at index %d:\nactual:   %#v\nexpected: %#v", i, a, b)
		}
		if (a.Vital == nil) != (b.Vital == nil) {
			t.Fatalf("ACE[%d] Vital nil mismatch: actual=%v expected=%v", i, a.Vital, b.Vital)
		}
		if a.Vital != nil && *a.Vital != *b.Vital {
			t.Fatalf("ACE[%d] Vital value mismatch: actual=%v expected=%v", i, *a.Vital, *b.Vital)
		}
	}
}
