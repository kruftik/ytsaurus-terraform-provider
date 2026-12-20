package accesscontrolobject

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

const accessControlObjectNamespacesRoot = ypath.Path("//sys/access_control_object_namespaces")

var (
	aclObjectType      = types.ObjectType{AttrTypes: acl.ACEAttrTypes}
	deletePollInterval = 1 * time.Second
	deleteWaitTimeout  = 2 * time.Minute
)

func namespacePath(name string) ypath.Path {
	return accessControlObjectNamespacesRoot.Child(ytsaurus.EscapeYPathLiteral(name))
}

func objectPath(namespace, name string) ypath.Path {
	return namespacePath(namespace).Child(ytsaurus.EscapeYPathLiteral(name))
}

func objectIDFromImportID(ctx context.Context, client ytsaurus.CypressNodeAttributeReader, importID string) (string, error) {
	if importID == "" || importID == "#" {
		return "", fmt.Errorf("import identifier must be namespace/name or a non-empty object ID prefixed with #")
	}
	if strings.HasPrefix(importID, "#") {
		return strings.TrimPrefix(importID, "#"), nil
	}
	namespace, name, ok := strings.Cut(importID, "/")
	if !ok || namespace == "" || name == "" {
		return "", fmt.Errorf("import identifier must be namespace/name or a non-empty object ID prefixed with #")
	}
	if client == nil {
		return "", fmt.Errorf("YTsaurus client is not configured")
	}

	p := objectPath(namespace, name).Attr("id")
	var objectID string
	if err := client.GetNode(ctx, p, &objectID, nil); err != nil {
		return "", fmt.Errorf("could not resolve access control object %q at %q: %w", importID, p, err)
	}
	if objectID == "" {
		return "", fmt.Errorf("access control object %q at %q resolved to an empty object ID", importID, p)
	}
	return objectID, nil
}

func flattenOptionalACL(ctx context.Context, remote []yt.ACE, prior types.List, importing bool) (types.List, diag.Diagnostics) {
	if !importing && prior.IsNull() {
		return types.ListNull(aclObjectType), nil
	}
	if len(remote) == 0 {
		if importing {
			return types.ListNull(aclObjectType), nil
		}
		return types.ListValue(aclObjectType, []attr.Value{})
	}
	return acl.FlattenACL(ctx, remote)
}

func flattenDataSourceACL(ctx context.Context, entries []yt.ACE) (types.List, diag.Diagnostics) {
	if len(entries) == 0 {
		return types.ListValue(aclObjectType, []attr.Value{})
	}
	return acl.FlattenACL(ctx, entries)
}

func inheritACLValue(v *bool) types.Bool {
	if v == nil {
		return types.BoolValue(true)
	}
	return types.BoolValue(*v)
}

func waitUntilObjectDeleted(ctx context.Context, client ytsaurus.CypressNodeExistenceChecker, objectID string) error {
	deadlineCtx, cancel := context.WithTimeout(ctx, deleteWaitTimeout)
	defer cancel()

	for {
		exists, err := ytsaurus.ObjectExistsByID(deadlineCtx, client, objectID)
		if err != nil {
			return err
		}
		if !exists {
			return nil
		}
		select {
		case <-deadlineCtx.Done():
			return deadlineCtx.Err()
		case <-time.After(deletePollInterval):
		}
	}
}
