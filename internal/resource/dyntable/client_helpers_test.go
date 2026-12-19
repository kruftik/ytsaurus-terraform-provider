package dyntable

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
	"go.ytsaurus.tech/yt/go/yterrors"
)

func TestMountCreatedTableRemovesTableWhenMountFails(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{values: map[string]any{}}
	mountErr := errors.New("mount failed")
	mount := func(context.Context) error { return mountErr }

	err := mountCreatedTable(ctx, client, mount, "1-2-3-4", "//tmp/t")
	if !errors.Is(err, mountErr) {
		t.Fatalf("expected mount error, got %v", err)
	}
	if len(client.removed) != 1 || client.removed[0] != "#1-2-3-4" {
		t.Fatalf("expected created table to be removed, got %v", client.removed)
	}
}

func TestMountCreatedTableNoCleanupOnSuccess(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{values: map[string]any{}}
	mount := func(context.Context) error { return nil }

	if err := mountCreatedTable(ctx, client, mount, "1-2-3-4", "//tmp/t"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(client.removed) != 0 {
		t.Fatalf("unexpected removals: %v", client.removed)
	}
}

func TestReadManagedAttributes(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{values: map[string]any{
		"optimize_for": "scan",
		"unmanaged":    "ignored",
	}}

	got, err := readManagedAttributes(ctx, client, ypath.Path("#1-2-3-4"), map[string]any{
		"optimize_for": "lookup", // prior value is irrelevant, only the key set matters
		"missing":      "gone",   // removed out-of-band: resolve error must be skipped
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]any{"optimize_for": "scan"}
	if len(got) != 1 || got["optimize_for"] != want["optimize_for"] {
		t.Fatalf("mismatch:\ngot:  %v\nwant: %v", got, want)
	}
}

// fakeClient implements cypressnode.Client for unit tests.
type fakeClient struct {
	values  map[string]any
	removed []string
}

func (c *fakeClient) CreateNode(context.Context, ypath.YPath, yt.NodeType, *yt.CreateNodeOptions) (yt.NodeID, error) {
	return yt.NodeID{}, nil
}

func (c *fakeClient) NodeExists(context.Context, ypath.YPath, *yt.NodeExistsOptions) (bool, error) {
	return true, nil
}

func (c *fakeClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	s := fmt.Sprint(p)
	idx := strings.LastIndex(s, "/@")
	if idx == -1 {
		return fmt.Errorf("unexpected path %q", s)
	}
	key := s[idx+2:]
	v, ok := c.values[key]
	if !ok {
		return yterrors.Err(yterrors.CodeResolveError, "no such attribute")
	}
	*(result.(*any)) = v
	return nil
}

func (c *fakeClient) SetNode(context.Context, ypath.YPath, any, *yt.SetNodeOptions) error {
	return nil
}

func (c *fakeClient) RemoveNode(_ context.Context, p ypath.YPath, _ *yt.RemoveNodeOptions) error {
	c.removed = append(c.removed, fmt.Sprint(p))
	return nil
}
