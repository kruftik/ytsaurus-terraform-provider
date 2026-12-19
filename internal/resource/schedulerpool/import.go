package schedulerpool

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
	"go.ytsaurus.tech/yt/go/ytwalk"

	"terraform-provider-ytsaurus/internal/ytsaurus"
)

func schedulerPoolIDFromImportID(ctx context.Context, client yt.Client, importID string) (string, error) {
	if strings.HasPrefix(importID, "#") {
		return ytsaurus.NamedObjectIDFromImportID(ctx, client, "", importID)
	}
	treeName, poolName, ok := strings.Cut(importID, "/")
	if !ok || treeName == "" || poolName == "" {
		return "", fmt.Errorf("import identifier must be pool_tree/pool_name or a non-empty object ID prefixed with #")
	}
	return schedulerPoolIDByName(ctx, client, treeName, poolName)
}

func schedulerPoolIDByName(ctx context.Context, client yt.Client, treeName, poolName string) (string, error) {
	if client == nil {
		return "", fmt.Errorf("YTsaurus client is not configured")
	}

	// Pool names are unique within a tree, but their paths depend on the parent
	// hierarchy. Search by name so nested pools do not require a full path.
	root := ypath.Path("//sys/pool_trees").Child(ytsaurus.EscapeYPathLiteral(treeName))
	type poolNode struct {
		ID   string `yson:"id,attr"`
		Name string `yson:"name,attr"`
	}
	var objectID string
	err := ytwalk.Do(ctx, client, &ytwalk.Walk{
		Root:       root,
		Attributes: []string{"id", "name"},
		Node:       &poolNode{},
		OnNode: func(p ypath.Path, node any) error {
			pool := node.(*poolNode)
			if p != root && pool.Name == poolName {
				objectID = pool.ID
			}
			return nil
		},
	})
	if err != nil {
		return "", fmt.Errorf("could not resolve pool %q in tree %q: %w", poolName, treeName, err)
	}
	if objectID == "" {
		return "", fmt.Errorf("pool %q was not found in tree %q", poolName, treeName)
	}
	return objectID, nil
}

// schedulerPoolTreeName decodes the tree component of @path, including escaped
// slashes and other special characters in the tree name.
func schedulerPoolTreeName(poolPath string) (string, bool) {
	if !strings.HasPrefix(poolPath, "//sys/pool_trees/") {
		return "", false
	}
	tokens, err := ypath.SplitTokens(poolPath)
	if err != nil || len(tokens) < 5 {
		return "", false
	}
	literal := strings.TrimPrefix(tokens[3], "/")
	var name strings.Builder
	for i := 0; i < len(literal); i++ {
		if literal[i] != '\\' {
			name.WriteByte(literal[i])
			continue
		}
		// SplitTokens has already validated all escape sequences.
		i++
		if literal[i] == 'x' {
			b, _ := strconv.ParseUint(literal[i+1:i+3], 16, 8)
			name.WriteByte(byte(b))
			i += 2
		} else {
			name.WriteByte(literal[i])
		}
	}
	return name.String(), true
}
