package accesscontrolobject

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
)

func TestNamespaceAndObjectPathsEscapeLiterals(t *testing.T) {
	if got := namespacePath("queries").String(); got != "//sys/access_control_object_namespaces/queries" {
		t.Fatalf("unexpected namespace path: %q", got)
	}
	if got := namespacePath(`team/ops@*`).String(); got != `//sys/access_control_object_namespaces/team\/ops\@\*` {
		t.Fatalf("unexpected escaped namespace path: %q", got)
	}
	if got := objectPath("queries", "team-analytics").String(); got != "//sys/access_control_object_namespaces/queries/team-analytics" {
		t.Fatalf("unexpected object path: %q", got)
	}
	if got := objectPath("queries", `a/b@c`).String(); got != `//sys/access_control_object_namespaces/queries/a\/b\@c` {
		t.Fatalf("unexpected escaped object path: %q", got)
	}
}

func TestObjectIDFromImportID(t *testing.T) {
	ctx := context.Background()

	t.Run("prefixed ID bypasses lookup", func(t *testing.T) {
		got, err := objectIDFromImportID(ctx, nil, "#1-2-3-4")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "1-2-3-4" {
			t.Fatalf("got %q, want 1-2-3-4", got)
		}
	})

	t.Run("namespace and name resolves via path", func(t *testing.T) {
		client := &fakeAttrReader{
			values: map[string]string{
				"//sys/access_control_object_namespaces/queries/team-analytics/@id": "a-b-c-d",
			},
		}
		got, err := objectIDFromImportID(ctx, client, "queries/team-analytics")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "a-b-c-d" {
			t.Fatalf("got %q, want a-b-c-d", got)
		}
	})

	t.Run("name containing slash is escaped as part of object name", func(t *testing.T) {
		client := &fakeAttrReader{
			values: map[string]string{
				`//sys/access_control_object_namespaces/queries/team\/sub/@id`: "e-f-0-1",
			},
		}
		got, err := objectIDFromImportID(ctx, client, "queries/team/sub")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "e-f-0-1" {
			t.Fatalf("got %q, want e-f-0-1", got)
		}
	})

	for _, bad := range []string{"", "#", "queries", "/name", "queries/"} {
		t.Run("rejects invalid "+bad, func(t *testing.T) {
			if _, err := objectIDFromImportID(ctx, &fakeAttrReader{}, bad); err == nil {
				t.Fatalf("expected error for import ID %q", bad)
			}
		})
	}

	t.Run("rejects nil client for namespace/name", func(t *testing.T) {
		if _, err := objectIDFromImportID(ctx, nil, "queries/nobody"); err == nil {
			t.Fatal("expected error for nil client")
		}
	})

	t.Run("propagates lookup error", func(t *testing.T) {
		client := &fakeAttrReader{err: errors.New("no such object")}
		_, err := objectIDFromImportID(ctx, client, "queries/missing")
		if err == nil || !strings.Contains(err.Error(), "no such object") {
			t.Fatalf("expected wrapped lookup error, got %v", err)
		}
	})

	t.Run("rejects empty resolved ID", func(t *testing.T) {
		client := &fakeAttrReader{
			values: map[string]string{
				"//sys/access_control_object_namespaces/queries/empty/@id": "",
			},
		}
		if _, err := objectIDFromImportID(ctx, client, "queries/empty"); err == nil {
			t.Fatal("expected error for empty resolved object ID")
		}
	})
}

func TestFlattenOptionalACL(t *testing.T) {
	ctx := context.Background()
	nullList := types.ListNull(aclObjectType)
	emptyList, _ := types.ListValue(aclObjectType, []attr.Value{})
	sampleACE := []yt.ACE{{
		Action:          yt.ActionAllow,
		Subjects:        []string{"analytics"},
		Permissions:     []string{yt.PermissionUse, yt.PermissionRead},
		InheritanceMode: acl.InheritanceModeObjectAndDescendants,
	}}

	t.Run("unmanaged prior stays null even when remote has ACEs", func(t *testing.T) {
		got, diags := flattenOptionalACL(ctx, sampleACE, nullList, false)
		if diags.HasError() {
			t.Fatalf("unexpected diags: %v", diags)
		}
		if !got.IsNull() {
			t.Fatalf("expected null list for unmanaged ACL, got %v", got)
		}
	})

	t.Run("managed empty stays empty list when remote is empty", func(t *testing.T) {
		got, diags := flattenOptionalACL(ctx, []yt.ACE{}, emptyList, false)
		if diags.HasError() {
			t.Fatalf("unexpected diags: %v", diags)
		}
		if got.IsNull() || len(got.Elements()) != 0 {
			t.Fatalf("expected non-null empty list, got %v", got)
		}
	})

	t.Run("managed non-empty flattens remote ACEs", func(t *testing.T) {
		got, diags := flattenOptionalACL(ctx, sampleACE, emptyList, false)
		if diags.HasError() {
			t.Fatalf("unexpected diags: %v", diags)
		}
		if got.IsNull() || len(got.Elements()) != 1 {
			t.Fatalf("expected 1 ACE, got %v", got)
		}
	})

	t.Run("import with empty remote returns null", func(t *testing.T) {
		got, diags := flattenOptionalACL(ctx, []yt.ACE{}, nullList, true)
		if diags.HasError() {
			t.Fatalf("unexpected diags: %v", diags)
		}
		if !got.IsNull() {
			t.Fatalf("expected null list on empty import, got %v", got)
		}
	})

	t.Run("import with non-empty remote populates list", func(t *testing.T) {
		got, diags := flattenOptionalACL(ctx, sampleACE, nullList, true)
		if diags.HasError() {
			t.Fatalf("unexpected diags: %v", diags)
		}
		if got.IsNull() || len(got.Elements()) != 1 {
			t.Fatalf("expected 1 imported ACE, got %v", got)
		}
	})
}

func TestWaitUntilObjectDeleted(t *testing.T) {
	origInterval := deletePollInterval
	origTimeout := deleteWaitTimeout
	deletePollInterval = time.Millisecond
	deleteWaitTimeout = 50 * time.Millisecond
	t.Cleanup(func() {
		deletePollInterval = origInterval
		deleteWaitTimeout = origTimeout
	})

	t.Run("succeeds after object disappears", func(t *testing.T) {
		checker := &fakeExistenceChecker{responses: []bool{true, true, false}}
		if err := waitUntilObjectDeleted(context.Background(), checker, "1-2-3-4"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if checker.calls != 3 {
			t.Fatalf("expected 3 existence checks, got %d", checker.calls)
		}
	})

	t.Run("returns error from checker", func(t *testing.T) {
		checker := &fakeExistenceChecker{err: errors.New("rpc failure")}
		if err := waitUntilObjectDeleted(context.Background(), checker, "1-2-3-4"); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("times out when object stays alive", func(t *testing.T) {
		checker := &fakeExistenceChecker{alwaysTrue: true}
		if err := waitUntilObjectDeleted(context.Background(), checker, "1-2-3-4"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", err)
		}
	})
}

type fakeAttrReader struct {
	values map[string]string
	err    error
}

func (f *fakeAttrReader) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	if f.err != nil {
		return f.err
	}
	v, ok := f.values[fmt.Sprint(p)]
	if !ok {
		return fmt.Errorf("unexpected lookup %q", p)
	}
	*(result.(*string)) = v
	return nil
}

type fakeExistenceChecker struct {
	responses  []bool
	alwaysTrue bool
	err        error
	calls      int
}

func (f *fakeExistenceChecker) NodeExists(_ context.Context, _ ypath.YPath, _ *yt.NodeExistsOptions) (bool, error) {
	f.calls++
	if f.err != nil {
		return false, f.err
	}
	if f.alwaysTrue {
		return true, nil
	}
	idx := f.calls - 1
	if idx >= len(f.responses) {
		return false, nil
	}
	return f.responses[idx], nil
}
