package ytsaurus

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

type fakeCypressNodeExistenceChecker struct {
	ok       bool
	err      error
	requests []string
}

func (c *fakeCypressNodeExistenceChecker) NodeExists(_ context.Context, p ypath.YPath, _ *yt.NodeExistsOptions) (bool, error) {
	c.requests = append(c.requests, fmt.Sprint(p))
	if c.err != nil {
		return false, c.err
	}
	return c.ok, nil
}

func TestObjectExistsByID(t *testing.T) {
	ctx := context.Background()

	t.Run("existing object", func(t *testing.T) {
		checker := &fakeCypressNodeExistenceChecker{ok: true}
		ok, err := ObjectExistsByID(ctx, checker, "1-2-3-4")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !ok {
			t.Fatal("expected object to exist")
		}
		if len(checker.requests) != 1 || checker.requests[0] != "#1-2-3-4" {
			t.Fatalf("unexpected requests: %#v", checker.requests)
		}
	})

	t.Run("missing object", func(t *testing.T) {
		checker := &fakeCypressNodeExistenceChecker{ok: false}
		ok, err := ObjectExistsByID(ctx, checker, "1-2-3-4")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ok {
			t.Fatal("expected object to be missing")
		}
	})

	t.Run("existence check error", func(t *testing.T) {
		wantErr := errors.New("exists failed")
		checker := &fakeCypressNodeExistenceChecker{err: wantErr}
		_, err := ObjectExistsByID(ctx, checker, "1-2-3-4")
		if !errors.Is(err, wantErr) {
			t.Fatalf("expected %v, got %v", wantErr, err)
		}
	})
}
