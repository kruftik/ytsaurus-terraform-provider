package dyntable

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
)

func TestUserAttributesUnmanagedOnNull(t *testing.T) {
	r := &dynamicTableResource{}

	attrs, managed, diags := r.userAttributes(context.Background(), types.DynamicNull())
	if diags.HasError() {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if managed {
		t.Fatal("top-level null must be unmanaged")
	}
	if len(attrs) != 0 {
		t.Fatalf("unmanaged attributes must be empty, got %v", attrs)
	}
}

func TestUserAttributesManagedObject(t *testing.T) {
	r := &dynamicTableResource{}
	value := types.DynamicValue(types.ObjectValueMust(
		map[string]attr.Type{"optimize_for": types.StringType},
		map[string]attr.Value{"optimize_for": types.StringValue("scan")},
	))

	attrs, managed, diags := r.userAttributes(context.Background(), value)
	if diags.HasError() {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if !managed {
		t.Fatal("object value must be managed")
	}
	if attrs["optimize_for"] != "scan" {
		t.Fatalf("attributes mismatch: %v", attrs)
	}
}

func TestUserAttributesReservedKey(t *testing.T) {
	r := &dynamicTableResource{}
	value := types.DynamicValue(types.ObjectValueMust(
		map[string]attr.Type{"schema": types.StringType},
		map[string]attr.Value{"schema": types.StringValue("x")},
	))

	_, _, diags := r.userAttributes(context.Background(), value)
	if !diags.HasError() {
		t.Fatal("reserved key must produce an error")
	}
}

func TestNeedsCommonUpdate(t *testing.T) {
	ctx := context.Background()
	nullACL, diags := acl.FlattenACL(ctx, nil)
	if diags.HasError() {
		t.Fatalf("unexpected diags: %v", diags)
	}
	base := DynamicTableModel{
		Account: types.StringValue("sys"),
		ACL:     nullACL,
	}

	same := base
	if needsCommonUpdate(same, base) {
		t.Fatal("unchanged account/acl must not need a common update")
	}

	changedAccount := base
	changedAccount.Account = types.StringValue("tmp")
	if !needsCommonUpdate(changedAccount, base) {
		t.Fatal("changed account must need a common update")
	}

	changedACL := base
	changedACL.ACL, diags = acl.FlattenACL(ctx, []yt.ACE{{Action: yt.ActionAllow, Subjects: []string{"users"}, Permissions: []string{yt.PermissionRead}}})
	if diags.HasError() {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if !needsCommonUpdate(changedACL, base) {
		t.Fatal("changed acl must need a common update")
	}

	vitalFalse, vitalTrue := false, true
	consumerFalse := base
	consumerFalse.ACL, diags = acl.FlattenACL(ctx, []yt.ACE{{
		Action:      yt.ActionAllow,
		Subjects:    []string{"consumer_sa"},
		Permissions: []string{yt.PermissionRegisterQueueConsumer},
		Vital:       &vitalFalse,
	}})
	if diags.HasError() {
		t.Fatalf("unexpected diags: %v", diags)
	}
	consumerTrue := base
	consumerTrue.ACL, diags = acl.FlattenACL(ctx, []yt.ACE{{
		Action:      yt.ActionAllow,
		Subjects:    []string{"consumer_sa"},
		Permissions: []string{yt.PermissionRegisterQueueConsumer},
		Vital:       &vitalTrue,
	}})
	if diags.HasError() {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if !needsCommonUpdate(consumerTrue, consumerFalse) {
		t.Fatal("changed vital flag on acl must need a common update")
	}
}
