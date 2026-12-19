package ytsaurus

import (
	"context"
	"fmt"
	"strings"

	"go.ytsaurus.tech/yt/go/ypath"
)

var ypathLiteralEscaper = strings.NewReplacer(
	`\`, `\\`, `/`, `\/`, `@`, `\@`, `&`, `\&`,
	`*`, `\*`, `[`, `\[`, `{`, `\{`,
)

// EscapeYPathLiteral escapes a name used as a single YPath component.
func EscapeYPathLiteral(name string) string {
	return ypathLiteralEscaper.Replace(name)
}

// NamedObjectIDFromImportID treats # prefixed identifiers as object IDs and
// all other identifiers as literal names, even when they look like object IDs.
func NamedObjectIDFromImportID(ctx context.Context, client CypressNodeAttributeReader, root ypath.Path, importID string) (string, error) {
	if importID == "" || importID == "#" {
		return "", fmt.Errorf("import identifier must be a name or a non-empty object ID prefixed with #")
	}
	if strings.HasPrefix(importID, "#") {
		return strings.TrimPrefix(importID, "#"), nil
	}
	if client == nil {
		return "", fmt.Errorf("YTsaurus client is not configured")
	}

	p := root.Child(EscapeYPathLiteral(importID)).Attr("id")
	var objectID string
	if err := client.GetNode(ctx, p, &objectID, nil); err != nil {
		return "", fmt.Errorf("could not resolve name %q at %q: %w", importID, p, err)
	}
	if objectID == "" {
		return "", fmt.Errorf("name %q at %q resolved to an empty object ID", importID, p)
	}
	return objectID, nil
}
