package nodevalue

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestDeleteValueRestoresOriginalValue(t *testing.T) {
	ctx := context.Background()
	p := ypath.Path("//home/doc/key")
	client := newFakeNodeValueClient()
	client.exists[p.String()] = true
	client.values[p.String()] = map[string]any{"current": "value"}

	private := fakeNodeValuePrivate{}
	diags := setOriginalValue(ctx, private, nodeValueOriginalValue{
		Exists: true,
		Value:  map[string]any{"old": int64(42)},
	})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	resource := &nodeValueResource{client: client}
	diags = resource.deleteValue(ctx, p, private)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if !client.exists[p.String()] {
		t.Fatalf("expected %q to still exist", p.String())
	}
	want := map[string]any{"old": int64(42)}
	if !reflect.DeepEqual(client.values[p.String()], want) {
		t.Fatalf("expected restored value %#v, got %#v", want, client.values[p.String()])
	}
}

func TestDeleteValueRemovesTerraformCreatedValue(t *testing.T) {
	ctx := context.Background()
	p := ypath.Path("//home/doc/key")
	client := newFakeNodeValueClient()
	client.exists[p.String()] = true
	client.values[p.String()] = "created"

	private := fakeNodeValuePrivate{}
	diags := setOriginalValue(ctx, private, nodeValueOriginalValue{Exists: false})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	resource := &nodeValueResource{client: client}
	diags = resource.deleteValue(ctx, p, private)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if client.exists[p.String()] {
		t.Fatalf("expected %q to be removed", p.String())
	}
	if len(client.removed) != 1 || client.removed[0] != p.String() {
		t.Fatalf("expected %q to be removed, got %v", p.String(), client.removed)
	}
}

func TestOriginalValuePrivateStateRoundTripsIntegers(t *testing.T) {
	ctx := context.Background()
	private := fakeNodeValuePrivate{}
	want := nodeValueOriginalValue{
		Exists: true,
		Value: map[string]any{
			"number": int64(42),
			"list":   []any{int64(1), "two"},
		},
	}

	diags := setOriginalValue(ctx, private, want)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	got, ok, diags := getOriginalValue(ctx, private)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !ok {
		t.Fatal("expected original value to be present")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %#v, got %#v", want, got)
	}
}

func TestMissingValueWithOriginalPreservesState(t *testing.T) {
	ctx := context.Background()
	private := fakeNodeValuePrivate{}
	diags := setOriginalValue(ctx, private, nodeValueOriginalValue{
		Exists: true,
		Value:  "old",
	})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	preserve, diags := preserveMissingValueState(ctx, private)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !preserve {
		t.Fatal("expected missing value with saved original to preserve state")
	}
}

func TestMissingValueWithoutOriginalCanRemoveState(t *testing.T) {
	ctx := context.Background()
	private := fakeNodeValuePrivate{}
	diags := setOriginalValue(ctx, private, nodeValueOriginalValue{Exists: false})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	preserve, diags := preserveMissingValueState(ctx, private)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if preserve {
		t.Fatal("expected Terraform-created missing value to be removable from state")
	}
}

type fakeNodeValuePrivate map[string][]byte

func (p fakeNodeValuePrivate) GetKey(_ context.Context, key string) ([]byte, diag.Diagnostics) {
	return p[key], nil
}

func (p fakeNodeValuePrivate) SetKey(_ context.Context, key string, value []byte) diag.Diagnostics {
	p[key] = value
	return nil
}

type fakeNodeValueClient struct {
	exists           map[string]bool
	values           map[string]any
	removed          []string
	removedRecursive []bool
}

func newFakeNodeValueClient() *fakeNodeValueClient {
	return &fakeNodeValueClient{
		exists: map[string]bool{},
		values: map[string]any{},
	}
}

func (c *fakeNodeValueClient) NodeExists(_ context.Context, p ypath.YPath, _ *yt.NodeExistsOptions) (bool, error) {
	return c.exists[fmt.Sprint(p)], nil
}

func (c *fakeNodeValueClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	value, ok := c.values[fmt.Sprint(p)]
	if !ok {
		return fmt.Errorf("missing value for %q", fmt.Sprint(p))
	}
	target, ok := result.(*any)
	if !ok {
		return fmt.Errorf("expected *any result, got %T", result)
	}
	*target = value
	return nil
}

func (c *fakeNodeValueClient) SetNode(_ context.Context, p ypath.YPath, value any, _ *yt.SetNodeOptions) error {
	c.exists[fmt.Sprint(p)] = true
	c.values[fmt.Sprint(p)] = value
	return nil
}

func (c *fakeNodeValueClient) RemoveNode(_ context.Context, p ypath.YPath, opts *yt.RemoveNodeOptions) error {
	c.exists[fmt.Sprint(p)] = false
	delete(c.values, fmt.Sprint(p))
	c.removed = append(c.removed, fmt.Sprint(p))
	c.removedRecursive = append(c.removedRecursive, opts != nil && opts.Recursive)
	return nil
}

func TestDeleteValueRemovesCreatedNodeRecursively(t *testing.T) {
	// A terraform-created node may hold a composite value; plain RemoveNode
	// fails with "cannot remove non-empty composite node".
	ctx := context.Background()
	p := ypath.Path("//home/doc/key")
	client := newFakeNodeValueClient()
	client.exists[p.String()] = true
	client.values[p.String()] = map[string]any{"child": "x"}

	private := fakeNodeValuePrivate{}
	if diags := setOriginalValue(ctx, private, nodeValueOriginalValue{Exists: false}); diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	r := &nodeValueResource{client: client}
	if diags := r.deleteValue(ctx, p, private); diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if len(client.removed) != 1 || client.removed[0] != p.String() {
		t.Fatalf("expected created node to be removed, got %v", client.removed)
	}
	if !client.removedRecursive[0] {
		t.Fatal("created node must be removed recursively")
	}
}

func TestSetOriginalValueStoresValidJSON(t *testing.T) {
	// terraform-plugin-framework private state rejects non-JSON payloads
	// ("JSON Invalid"), so the stored bytes must always be valid JSON.
	ctx := context.Background()
	private := fakeNodeValuePrivate{}

	diags := setOriginalValue(ctx, private, nodeValueOriginalValue{
		Exists: true,
		Value:  map[string]any{"nested": map[string]any{"answer": int64(42)}, "entity": nil},
	})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	payload := private[nodeValueOriginalValueStateKey]
	if !json.Valid(payload) {
		t.Fatalf("private state payload must be valid JSON, got: %s", payload)
	}
}
