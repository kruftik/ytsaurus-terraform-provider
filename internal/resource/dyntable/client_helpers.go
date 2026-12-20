package dyntable

import (
	"context"
	"fmt"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yterrors"

	"terraform-provider-ytsaurus/internal/resource/cypressnode"
)

// mountCreatedTable mounts a freshly created table; on failure it removes the
// table so a failed create leaves nothing behind.
func mountCreatedTable(ctx context.Context, client cypressnode.Client, mount func(context.Context) error, objectID, nodePath string) error {
	if err := mount(ctx); err != nil {
		if cleanupErr := client.RemoveNode(ctx, ypath.Path("#"+objectID), nil); cleanupErr != nil {
			return fmt.Errorf("%w. Also could not remove created dynamic table %q: %v", err, nodePath, cleanupErr)
		}
		return err
	}
	return nil
}

// readManagedAttributes reads back only the attribute keys present in prior
// (the managed set). Keys whose attribute no longer exists are skipped so the
// next plan shows them as attributes to (re)set.
func readManagedAttributes(ctx context.Context, client cypressnode.Client, idPath ypath.Path, prior map[string]any) (map[string]any, error) {
	current := map[string]any{}
	for k := range prior {
		var v any
		if err := client.GetNode(ctx, idPath.Attr(k), &v, nil); err != nil {
			if yterrors.ContainsResolveError(err) {
				continue
			}
			return nil, err
		}
		current[k] = v
	}
	return current, nil
}
