package dyntable

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Keys managed by dedicated resource attributes or set by the provider itself;
// allowing them inside `attributes` would create conflicting writers.
var reservedAttributeKeys = map[string]struct{}{
	"path":               {},
	"account":            {},
	"acl":                {},
	"schema":             {},
	"dynamic":            {},
	"terraform_resource": {},
}

func validateAttributeKeys(attrs map[string]any) error {
	var bad []string
	for k := range attrs {
		if _, ok := reservedAttributeKeys[k]; ok {
			bad = append(bad, k)
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("attributes must not contain reserved keys: %s", strings.Join(bad, ", "))
	}
	return nil
}

// diffAttributes returns the keys to set (added or changed in next) and the
// keys to remove (present in prior but gone from next).
func diffAttributes(prior, next map[string]any) (toSet map[string]any, toRemove []string) {
	toSet = map[string]any{}
	for k, v := range next {
		if pv, ok := prior[k]; !ok || !reflect.DeepEqual(pv, v) {
			toSet[k] = v
		}
	}
	for k := range prior {
		if _, ok := next[k]; !ok {
			toRemove = append(toRemove, k)
		}
	}
	sort.Strings(toRemove)
	return toSet, toRemove
}

// mountAction returns the operation ("mount", "unmount" or "") needed to bring
// a table from its current @expected_tablet_state to the desired mounted flag.
func mountAction(expectedTabletState string, wantMounted bool) string {
	if wantMounted && expectedTabletState != "mounted" {
		return "mount"
	}
	if !wantMounted && expectedTabletState != "unmounted" {
		return "unmount"
	}
	return ""
}
