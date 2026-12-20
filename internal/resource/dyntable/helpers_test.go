package dyntable

import (
	"reflect"
	"strings"
	"testing"
)

func TestDiffAttributes(t *testing.T) {
	prior := map[string]any{
		"optimize_for":      "scan",
		"compression_codec": "zstd_3",
		"min_data_ttl":      int64(0),
	}
	next := map[string]any{
		"optimize_for":      "lookup", // changed
		"compression_codec": "zstd_3", // unchanged
		"max_data_ttl":      int64(5), // added
	}

	toSet, toRemove := diffAttributes(prior, next)

	wantSet := map[string]any{"optimize_for": "lookup", "max_data_ttl": int64(5)}
	if !reflect.DeepEqual(toSet, wantSet) {
		t.Fatalf("toSet mismatch:\ngot:  %v\nwant: %v", toSet, wantSet)
	}
	if !reflect.DeepEqual(toRemove, []string{"min_data_ttl"}) {
		t.Fatalf("toRemove mismatch: %v", toRemove)
	}
}

func TestDiffAttributesEmpty(t *testing.T) {
	toSet, toRemove := diffAttributes(map[string]any{}, map[string]any{})
	if len(toSet) != 0 || len(toRemove) != 0 {
		t.Fatalf("expected empty diff, got %v %v", toSet, toRemove)
	}
}

func TestValidateAttributeKeys(t *testing.T) {
	if err := validateAttributeKeys(map[string]any{"optimize_for": "scan"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	err := validateAttributeKeys(map[string]any{"schema": "x", "dynamic": true, "optimize_for": "scan"})
	if err == nil {
		t.Fatal("expected error for reserved keys")
	}
	for _, key := range []string{"schema", "dynamic"} {
		if !strings.Contains(err.Error(), key) {
			t.Fatalf("error %q must mention %q", err.Error(), key)
		}
	}
}

func TestMountAction(t *testing.T) {
	cases := []struct {
		state       string
		wantMounted bool
		want        string
	}{
		{"mounted", true, ""},
		{"mounted", false, "unmount"},
		{"unmounted", true, "mount"},
		{"unmounted", false, ""},
		{"frozen", true, "mount"},
		{"frozen", false, "unmount"},
	}
	for _, c := range cases {
		if got := mountAction(c.state, c.wantMounted); got != c.want {
			t.Errorf("mountAction(%q, %v) = %q, want %q", c.state, c.wantMounted, got, c.want)
		}
	}
}
