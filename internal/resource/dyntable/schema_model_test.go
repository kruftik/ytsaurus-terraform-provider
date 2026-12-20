package dyntable

import (
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	ytschema "go.ytsaurus.tech/yt/go/schema"
)

func TestToYTSchema(t *testing.T) {
	strictTrue := true
	m := SchemaModel{
		Strict:     types.BoolValue(true),
		UniqueKeys: types.BoolValue(true),
		Columns: []ColumnModel{
			{
				Name:      types.StringValue("user"),
				Type:      types.StringValue("string"),
				Key:       types.BoolValue(true),
				SortOrder: types.StringValue("ascending"),
				Required:  types.BoolValue(true),
			},
			{
				Name:      types.StringValue("rev"),
				Type:      types.StringValue("uint64"),
				Key:       types.BoolValue(true),
				SortOrder: types.StringValue("descending"),
				Required:  types.BoolValue(false),
			},
			{
				// Non-key column: sort_order default "ascending" must be IGNORED.
				Name:      types.StringValue("payload"),
				Type:      types.StringValue("any"),
				Key:       types.BoolValue(false),
				SortOrder: types.StringValue("ascending"),
				Required:  types.BoolValue(false),
			},
		},
	}

	// NB: type names are passed through verbatim; the YT type "string" is
	// ytschema.TypeBytes in the go SDK (ytschema.TypeString is "utf8").
	want := ytschema.Schema{
		Strict:     &strictTrue,
		UniqueKeys: true,
		Columns: []ytschema.Column{
			{Name: "user", Type: ytschema.Type("string"), SortOrder: ytschema.SortAscending, Required: true},
			{Name: "rev", Type: ytschema.TypeUint64, SortOrder: ytschema.SortDescending},
			{Name: "payload", Type: ytschema.TypeAny},
		},
	}

	got := toYTSchema(m)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("toYTSchema mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestFromYTSchema(t *testing.T) {
	strictTrue := true
	s := ytschema.Schema{
		Strict:     &strictTrue,
		UniqueKeys: true,
		Columns: []ytschema.Column{
			{Name: "user", Type: ytschema.TypeString, SortOrder: ytschema.SortAscending, Required: true},
			{Name: "rev", Type: ytschema.TypeUint64, SortOrder: ytschema.SortDescending},
			{Name: "payload", Type: ytschema.TypeAny, Expression: "farm_hash(user)"},
		},
	}

	got := fromYTSchema(s)

	if !got.Strict.ValueBool() || !got.UniqueKeys.ValueBool() {
		t.Fatalf("strict/unique_keys mismatch: %+v", got)
	}
	if len(got.Columns) != 3 {
		t.Fatalf("expected 3 columns, got %d", len(got.Columns))
	}
	if !got.Columns[0].Key.ValueBool() || got.Columns[0].SortOrder.ValueString() != "ascending" {
		t.Fatalf("column 0 key/sort_order mismatch: %+v", got.Columns[0])
	}
	if !got.Columns[1].Key.ValueBool() || got.Columns[1].SortOrder.ValueString() != "descending" {
		t.Fatalf("column 1 key/sort_order mismatch: %+v", got.Columns[1])
	}
	// Non-key column gets the schema default "ascending" so it matches the
	// plan-time default and produces no diff.
	if got.Columns[2].Key.ValueBool() || got.Columns[2].SortOrder.ValueString() != "ascending" {
		t.Fatalf("column 2 key/sort_order mismatch: %+v", got.Columns[2])
	}
	// Empty optional strings map to null (not ""), set ones map to values.
	if !got.Columns[0].Expression.IsNull() {
		t.Fatalf("column 0 expression should be null: %+v", got.Columns[0])
	}
	if got.Columns[2].Expression.ValueString() != "farm_hash(user)" {
		t.Fatalf("column 2 expression mismatch: %+v", got.Columns[2])
	}
}

func TestFromYTSchemaNilStrictDefaultsTrue(t *testing.T) {
	got := fromYTSchema(ytschema.Schema{})
	if !got.Strict.ValueBool() {
		t.Fatal("nil Strict must default to true")
	}
}

func TestSchemaRoundTrip(t *testing.T) {
	strictTrue := true
	s := ytschema.Schema{
		Strict:     &strictTrue,
		UniqueKeys: false,
		Columns: []ytschema.Column{
			{Name: "instant", Type: ytschema.TypeString},
			{Name: "payload", Type: ytschema.TypeAny},
		},
	}
	got := toYTSchema(fromYTSchema(s))
	if !got.Equal(s) {
		t.Fatalf("round trip mismatch:\ngot:  %+v\nwant: %+v", got, s)
	}
}
