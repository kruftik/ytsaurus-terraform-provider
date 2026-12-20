package ytsaurus

import "strings"

var ypathLiteralEscaper = strings.NewReplacer(
	`\`, `\\`, `/`, `\/`, `@`, `\@`, `&`, `\&`,
	`*`, `\*`, `[`, `\[`, `{`, `\{`,
)

// EscapeYPathLiteral escapes a name used as a single YPath component.
func EscapeYPathLiteral(name string) string {
	return ypathLiteralEscaper.Replace(name)
}
