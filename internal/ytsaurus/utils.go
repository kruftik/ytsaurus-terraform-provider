package ytsaurus

import (
	"context"
	"fmt"
	"strings"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

type CypressNodeExistenceChecker interface {
	NodeExists(ctx context.Context, path ypath.YPath, options *yt.NodeExistsOptions) (bool, error)
}

func objectPathByID(id string) ypath.Path {
	return ypath.Path(fmt.Sprintf("#%s", strings.TrimPrefix(id, "#")))
}

func GetObjectByID(ctx context.Context, client yt.Client, id string, result any) error {
	p := objectPathByID(id).Attrs()
	return client.GetNode(ctx, p, result, nil)
}

func ObjectExistsByID(ctx context.Context, client CypressNodeExistenceChecker, id string) (bool, error) {
	if client == nil {
		return false, fmt.Errorf("YTsaurus client is not configured")
	}

	return client.NodeExists(ctx, objectPathByID(id), nil)
}

func RemoveIfExists(ctx context.Context, client yt.Client, p ypath.Path) error {
	ok, err := client.NodeExists(ctx, p, nil)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return client.RemoveNode(ctx, p, nil)
}
