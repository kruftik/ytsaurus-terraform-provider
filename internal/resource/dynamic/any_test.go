package dynamic

import (
	"context"
	"math"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.ytsaurus.tech/yt/go/yson"
)

func TestValueToGoSupportsTopLevelPrimitives(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name  string
		value types.Dynamic
		want  any
	}{
		{
			name:  "string",
			value: types.DynamicValue(types.StringValue("hello")),
			want:  "hello",
		},
		{
			name:  "integer number",
			value: types.DynamicValue(types.NumberValue(new(big.Float).SetInt64(42))),
			want:  int64(42),
		},
		{
			name:  "fractional number",
			value: types.DynamicValue(types.NumberValue(big.NewFloat(3.14))),
			want:  3.14,
		},
		{
			name:  "bool",
			value: types.DynamicValue(types.BoolValue(true)),
			want:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, managed, diags := ValueToGo(ctx, tt.value)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			if !managed {
				t.Fatal("expected value to be managed")
			}
			assertEqualValue(t, got, tt.want)
		})
	}
}

func TestValueToGoPreservesUint64Numbers(t *testing.T) {
	maxUint64 := ^uint64(0)

	got, managed, diags := ValueToGo(
		context.Background(),
		types.DynamicValue(types.NumberValue(new(big.Float).SetUint64(maxUint64))),
	)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !managed {
		t.Fatal("expected value to be managed")
	}
	assertEqualValue(t, got, maxUint64)
}

func TestValueToGoRejectsOutOfRangeIntegerNumbers(t *testing.T) {
	hugeInteger := new(big.Int).Lsh(big.NewInt(1), 100)
	number := new(big.Float).SetPrec(256).SetInt(hugeInteger)

	_, _, diags := ValueToGo(
		context.Background(),
		types.DynamicValue(types.NumberValue(number)),
	)
	if !diags.HasError() {
		t.Fatal("expected diagnostics for out-of-range integer")
	}
}

func TestValueToGoIncludingNullTreatsTopLevelNullAsManaged(t *testing.T) {
	got, managed, diags := ValueToGoIncludingNull(context.Background(), types.DynamicNull())
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !managed {
		t.Fatal("expected null value to be managed")
	}
	if got != nil {
		t.Fatalf("expected nil Go value, got %#v", got)
	}
}

func TestValueToGoRejectsUnknownValue(t *testing.T) {
	_, managed, diags := ValueToGo(context.Background(), types.DynamicUnknown())
	if !diags.HasError() {
		t.Fatal("expected diagnostics for unknown value")
	}
	if managed {
		t.Fatal("expected unknown value to be unmanaged")
	}
}

func TestValueFromGoSupportsTimeValues(t *testing.T) {
	ctx := context.Background()
	timestamp := time.Date(2026, 5, 23, 12, 34, 56, 789000000, time.FixedZone("UTC+3", 3*60*60))

	tests := []struct {
		name  string
		value any
		want  string
	}{
		{
			name:  "time.Time",
			value: timestamp,
			want:  "2026-05-23T09:34:56.789Z",
		},
		{
			name:  "yson.Time",
			value: yson.Time(timestamp),
			want:  "2026-05-23T09:34:56.789Z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dynamicValue, diags := ValueFromGoMatching(tt.value, types.DynamicNull())
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}

			got, managed, diags := ValueToGo(ctx, dynamicValue)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			if !managed {
				t.Fatal("expected value to be managed")
			}
			assertEqualValue(t, got, tt.want)
		})
	}
}

func TestValueFromGoMatchingPreservesCollectionTypes(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name         string
		value        any
		previous     types.Dynamic
		assertResult func(t *testing.T, value types.Dynamic)
		want         any
	}{
		{
			name:  "list",
			value: []string{"a", "b"},
			previous: types.DynamicValue(types.ListValueMust(types.StringType, []attr.Value{
				types.StringValue("old"),
			})),
			assertResult: func(t *testing.T, value types.Dynamic) {
				t.Helper()
				listValue, ok := value.UnderlyingValue().(types.List)
				if !ok {
					t.Fatalf("expected types.List, got %T", value.UnderlyingValue())
				}
				if !listValue.ElementType(ctx).Equal(types.StringType) {
					t.Fatalf("expected string list element type, got %s", listValue.ElementType(ctx).String())
				}
			},
			want: []any{"a", "b"},
		},
		{
			name:  "set",
			value: []string{"a", "b"},
			previous: types.DynamicValue(types.SetValueMust(types.StringType, []attr.Value{
				types.StringValue("old"),
			})),
			assertResult: func(t *testing.T, value types.Dynamic) {
				t.Helper()
				setValue, ok := value.UnderlyingValue().(types.Set)
				if !ok {
					t.Fatalf("expected types.Set, got %T", value.UnderlyingValue())
				}
				if !setValue.ElementType(ctx).Equal(types.StringType) {
					t.Fatalf("expected string set element type, got %s", setValue.ElementType(ctx).String())
				}
			},
			want: []any{"a", "b"},
		},
		{
			name:  "map",
			value: map[string]string{"first": "a", "second": "b"},
			previous: types.DynamicValue(types.MapValueMust(types.StringType, map[string]attr.Value{
				"first": types.StringValue("old"),
			})),
			assertResult: func(t *testing.T, value types.Dynamic) {
				t.Helper()
				mapValue, ok := value.UnderlyingValue().(types.Map)
				if !ok {
					t.Fatalf("expected types.Map, got %T", value.UnderlyingValue())
				}
				if !mapValue.ElementType(ctx).Equal(types.StringType) {
					t.Fatalf("expected string map element type, got %s", mapValue.ElementType(ctx).String())
				}
			},
			want: map[string]any{"first": "a", "second": "b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dynamicValue, diags := ValueFromGoMatching(tt.value, tt.previous)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			tt.assertResult(t, dynamicValue)

			got, managed, diags := ValueToGo(ctx, dynamicValue)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			if !managed {
				t.Fatal("expected value to be managed")
			}
			assertEqualValue(t, got, tt.want)
		})
	}
}

func TestValueFromGoMatchingExpandsNestedObjectTypes(t *testing.T) {
	ctx := context.Background()
	number := func(value int64) attr.Value {
		return types.NumberValue(new(big.Float).SetInt64(value))
	}

	previousIOConfig := types.ObjectValueMust(
		map[string]attr.Type{
			"desired_request_size": types.NumberType,
			"read_thread_count":    types.NumberType,
			"write_thread_count":   types.NumberType,
		},
		map[string]attr.Value{
			"desired_request_size": number(1),
			"read_thread_count":    number(2),
			"write_thread_count":   number(3),
		},
	)
	previous := types.DynamicValue(types.ObjectValueMust(
		map[string]attr.Type{
			"io_config": previousIOConfig.Type(ctx),
		},
		map[string]attr.Value{
			"io_config": previousIOConfig,
		},
	))

	value := map[string]any{
		"io_config": map[string]any{
			"aux_thread_count":     int64(4),
			"desired_request_size": int64(1),
			"fsync_thread_count":   int64(5),
			"read_thread_count":    int64(2),
			"write_thread_count":   int64(3),
		},
	}

	dynamicValue, diags := ValueFromGoMatching(value, previous)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	topObject, ok := dynamicValue.UnderlyingValue().(types.Object)
	if !ok {
		t.Fatalf("expected types.Object, got %T", dynamicValue.UnderlyingValue())
	}
	ioConfigType, ok := topObject.AttributeTypes(ctx)["io_config"].(types.ObjectType)
	if !ok {
		t.Fatalf("expected io_config object type, got %T", topObject.AttributeTypes(ctx)["io_config"])
	}
	for _, key := range []string{"aux_thread_count", "desired_request_size", "fsync_thread_count", "read_thread_count", "write_thread_count"} {
		if _, ok := ioConfigType.AttrTypes[key]; !ok {
			t.Fatalf("expected io_config type to include %q, got %v", key, ioConfigType.AttrTypes)
		}
	}

	got, managed, diags := ValueToGo(ctx, dynamicValue)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !managed {
		t.Fatal("expected value to be managed")
	}
	assertEqualValue(t, got, value)
}

func TestValueFromGoMatchingReturnsTypedNullForPreviousCollections(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name         string
		previous     types.Dynamic
		wantTypeName string
	}{
		{
			name: "object",
			previous: types.DynamicValue(types.ObjectValueMust(
				map[string]attr.Type{"name": types.StringType},
				map[string]attr.Value{"name": types.StringValue("old")},
			)),
			wantTypeName: "types.Object",
		},
		{
			name: "map",
			previous: types.DynamicValue(types.MapValueMust(types.StringType, map[string]attr.Value{
				"name": types.StringValue("old"),
			})),
			wantTypeName: "types.Map",
		},
		{
			name: "list",
			previous: types.DynamicValue(types.ListValueMust(types.StringType, []attr.Value{
				types.StringValue("old"),
			})),
			wantTypeName: "types.List",
		},
		{
			name: "set",
			previous: types.DynamicValue(types.SetValueMust(types.StringType, []attr.Value{
				types.StringValue("old"),
			})),
			wantTypeName: "types.Set",
		},
		{
			name: "tuple",
			previous: types.DynamicValue(types.TupleValueMust(
				[]attr.Type{types.StringType},
				[]attr.Value{types.StringValue("old")},
			)),
			wantTypeName: "types.Tuple",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dynamicValue, diags := ValueFromGoMatching(nil, tt.previous)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}

			underlying := dynamicValue.UnderlyingValue()
			if underlying == nil {
				t.Fatal("expected typed null underlying value")
			}
			if !underlying.IsNull() {
				t.Fatalf("expected typed null, got %s", underlying.String())
			}
			if !underlying.Type(ctx).Equal(tt.previous.UnderlyingValue().Type(ctx)) {
				t.Fatalf("expected %s to preserve previous type, got %T", tt.wantTypeName, underlying)
			}
		})
	}
}

func TestValueFromGoRejectsUnsupportedMapKeys(t *testing.T) {
	_, err := ValueFromGo(map[int]string{1: "one"})
	if err == nil {
		t.Fatal("expected unsupported map key error")
	}
}

func assertEqualValue(t *testing.T, got any, want any) {
	t.Helper()

	gotFloat, gotIsFloat := got.(float64)
	wantFloat, wantIsFloat := want.(float64)
	if gotIsFloat && wantIsFloat {
		if math.Abs(gotFloat-wantFloat) > 1e-9 {
			t.Fatalf("expected %v, got %v", want, got)
		}
		return
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v (%T), got %v (%T)", want, want, got, got)
	}
}
