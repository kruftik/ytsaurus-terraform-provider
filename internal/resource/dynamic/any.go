package dynamic

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"go.ytsaurus.tech/yt/go/yson"
)

func MapToGo(ctx context.Context, value types.Dynamic) (map[string]any, bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	goValue, managed, diags := ValueToGo(ctx, value)
	if diags.HasError() || !managed {
		return nil, managed, diags
	}

	result, ok := goValue.(map[string]any)
	if !ok {
		diags.AddError(
			"Invalid value type",
			fmt.Sprintf("Value must be an object or map, got %T.", goValue),
		)
		return nil, false, diags
	}

	return result, true, diags
}

func ValueToGo(ctx context.Context, value types.Dynamic) (any, bool, diag.Diagnostics) {
	return valueToGo(ctx, value, false)
}

func ValueToGoIncludingNull(ctx context.Context, value types.Dynamic) (any, bool, diag.Diagnostics) {
	return valueToGo(ctx, value, true)
}

func valueToGo(ctx context.Context, value types.Dynamic, manageNull bool) (any, bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	if value.IsNull() {
		return nil, manageNull, diags
	}
	if value.IsUnknown() {
		diags.AddError(
			"Unknown value",
			"Value is unknown and cannot be written to YTsaurus.",
		)
		return nil, false, diags
	}

	terraformValue, err := value.ToTerraformValue(ctx)
	if err != nil {
		diags.AddError(
			"Error converting value",
			fmt.Sprintf("Could not convert value to Terraform value, unexpected error: %q", err.Error()),
		)
		return nil, false, diags
	}

	goValue, err := ToGo(terraformValue)
	if err != nil {
		diags.AddError(
			"Error converting value",
			fmt.Sprintf("Could not convert value to YTsaurus value, unexpected error: %q", err.Error()),
		)
	}

	return goValue, true, diags
}

func MapValueFromGo(value map[string]any, previousValue types.Dynamic) (types.Dynamic, diag.Diagnostics) {
	return ValueFromGoMatching(value, previousValue)
}

func ValueFromGoMatching(value any, previousValue types.Dynamic) (types.Dynamic, diag.Diagnostics) {
	var diags diag.Diagnostics

	var previous attr.Value
	if !previousValue.IsNull() && !previousValue.IsUnknown() {
		previous = previousValue.UnderlyingValue()
	}

	attributeValue, err := attrValueFromGoMatching(context.Background(), value, previous)
	if err != nil {
		diags.AddError(
			"Error converting value",
			fmt.Sprintf("Could not convert YTsaurus value to Terraform value, unexpected error: %q", err.Error()),
		)
		return types.DynamicUnknown(), diags
	}

	return types.DynamicValue(attributeValue), diags
}

func ValueFromGo(value any) (types.Dynamic, error) {
	attributeValue, err := attrValueFromGo(value)
	if err != nil {
		return types.DynamicUnknown(), err
	}
	return types.DynamicValue(attributeValue), nil
}

func ToGo(value tftypes.Value) (any, error) {
	if value.Type() == nil || value.IsNull() {
		return nil, nil
	}
	if !value.IsKnown() {
		return nil, fmt.Errorf("unknown values are not supported")
	}

	var stringValue string
	if err := value.As(&stringValue); err == nil {
		return stringValue, nil
	}

	var boolValue bool
	if err := value.As(&boolValue); err == nil {
		return boolValue, nil
	}

	var numberValue big.Float
	if err := value.As(&numberValue); err == nil {
		return numberToGo(&numberValue)
	}

	var mapValue map[string]tftypes.Value
	if err := value.As(&mapValue); err == nil {
		result := make(map[string]any, len(mapValue))
		for key, element := range mapValue {
			goValue, err := ToGo(element)
			if err != nil {
				return nil, err
			}
			result[key] = goValue
		}
		return result, nil
	}

	var listValue []tftypes.Value
	if err := value.As(&listValue); err == nil {
		result := make([]any, 0, len(listValue))
		for _, element := range listValue {
			goValue, err := ToGo(element)
			if err != nil {
				return nil, err
			}
			result = append(result, goValue)
		}
		return result, nil
	}

	return nil, fmt.Errorf("unsupported Terraform value type %s", value.Type().String())
}

func attrValueFromGoMatching(ctx context.Context, value any, previous attr.Value) (attr.Value, error) {
	if previous == nil || previous.IsNull() || previous.IsUnknown() {
		return attrValueFromGo(value)
	}
	if value == nil {
		return nullValueForType(ctx, previous.Type(ctx))
	}

	if dynamicValue, ok := previous.(types.Dynamic); ok {
		attributeValue, err := attrValueFromGoMatching(ctx, value, dynamicValue.UnderlyingValue())
		if err != nil {
			return nil, err
		}
		return types.DynamicValue(attributeValue), nil
	}

	switch previousValue := previous.(type) {
	case types.String:
		stringValue, ok := value.(string)
		if !ok {
			return attrValueFromGo(value)
		}
		return types.StringValue(stringValue), nil
	case types.Bool:
		boolValue, ok := value.(bool)
		if !ok {
			return attrValueFromGo(value)
		}
		return types.BoolValue(boolValue), nil
	case types.Number:
		return numberValueFromGo(value)
	case types.Object:
		mapValue, ok := mapFromValue(value)
		if !ok {
			return attrValueFromGo(value)
		}
		return objectValueFromMapMatching(ctx, mapValue, previousValue)
	case types.Map:
		mapValue, ok := mapFromValue(value)
		if !ok {
			return attrValueFromGo(value)
		}
		return mapValueFromMapMatching(ctx, mapValue, previousValue)
	case types.List:
		sliceValue, ok := sliceFromValue(value)
		if !ok {
			return attrValueFromGo(value)
		}
		return listValueFromSliceMatching(ctx, sliceValue, previousValue)
	case types.Set:
		sliceValue, ok := sliceFromValue(value)
		if !ok {
			return attrValueFromGo(value)
		}
		return setValueFromSliceMatching(ctx, sliceValue, previousValue)
	case types.Tuple:
		sliceValue, ok := sliceFromValue(value)
		if !ok {
			return attrValueFromGo(value)
		}
		return tupleValueFromSliceMatching(ctx, sliceValue, previousValue)
	default:
		return attrValueFromGo(value)
	}
}

func attrValueFromGo(value any) (attr.Value, error) {
	if value == nil {
		return types.DynamicNull(), nil
	}

	switch typed := value.(type) {
	case string:
		return types.StringValue(typed), nil
	case bool:
		return types.BoolValue(typed), nil
	case time.Time:
		return types.StringValue(typed.UTC().Format(time.RFC3339Nano)), nil
	case yson.Time:
		if typed.IsZero() {
			return types.DynamicNull(), nil
		}
		return types.StringValue(time.Time(typed).UTC().Format(time.RFC3339Nano)), nil
	case *big.Float:
		return types.NumberValue(typed), nil
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return numberValueFromGo(typed)
	case map[string]any:
		return objectValueFromMap(typed)
	case []any:
		return tupleValueFromSlice(typed)
	default:
		return attrValueFromReflect(value)
	}
}

func attrValueFromReflect(value any) (attr.Value, error) {
	reflectValue := reflect.ValueOf(value)
	switch reflectValue.Kind() {
	case reflect.Map:
		if reflectValue.Type().Key().Kind() != reflect.String {
			return nil, fmt.Errorf("unsupported map key type %s", reflectValue.Type().Key().String())
		}
		result := make(map[string]any, reflectValue.Len())
		iter := reflectValue.MapRange()
		for iter.Next() {
			result[iter.Key().String()] = iter.Value().Interface()
		}
		return objectValueFromMap(result)
	case reflect.Slice, reflect.Array:
		result := make([]any, 0, reflectValue.Len())
		for i := 0; i < reflectValue.Len(); i++ {
			result = append(result, reflectValue.Index(i).Interface())
		}
		return tupleValueFromSlice(result)
	default:
		return nil, fmt.Errorf("unsupported Go value type %T", value)
	}
}

func objectValueFromMap(value map[string]any) (attr.Value, error) {
	attributeTypes := make(map[string]attr.Type, len(value))
	elements := make(map[string]attr.Value, len(value))

	for key, element := range value {
		dynamicValue, err := ValueFromGo(element)
		if err != nil {
			return nil, err
		}
		attributeTypes[key] = types.DynamicType
		elements[key] = dynamicValue
	}

	objectValue, diags := types.ObjectValue(attributeTypes, elements)
	if diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return objectValue, nil
}

func objectValueFromMapMatching(ctx context.Context, value map[string]any, previous types.Object) (attr.Value, error) {
	previousAttributeTypes := previous.AttributeTypes(ctx)
	previousAttributes := previous.Attributes()
	attributeTypes := make(map[string]attr.Type, len(previousAttributeTypes)+len(value))
	elements := make(map[string]attr.Value, len(value))

	for key, element := range value {
		previousAttribute := previousAttributes[key]
		attributeValue, err := attrValueFromGoMatching(ctx, element, previousAttribute)
		if err != nil {
			return nil, err
		}
		attributeTypes[key] = attributeValue.Type(ctx)
		elements[key] = attributeValue
	}
	for key, attributeType := range previousAttributeTypes {
		if _, ok := elements[key]; ok {
			continue
		}
		attributeTypes[key] = attributeType
		nullValue, err := nullValueForType(ctx, attributeType)
		if err != nil {
			return nil, err
		}
		elements[key] = nullValue
	}

	objectValue, diags := types.ObjectValue(attributeTypes, elements)
	if diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return objectValue, nil
}

func mapValueFromMapMatching(ctx context.Context, value map[string]any, previous types.Map) (attr.Value, error) {
	elementType := previous.ElementType(ctx)
	previousElements := previous.Elements()
	elements := make(map[string]attr.Value, len(value))

	for key, element := range value {
		previousElement := previousElements[key]
		attributeValue, err := collectionElementValueFromGo(ctx, element, elementType, previousElement)
		if err != nil {
			return nil, err
		}
		elements[key] = attributeValue
	}

	mapValue, diags := types.MapValue(elementType, elements)
	if diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return mapValue, nil
}

func tupleValueFromSlice(value []any) (attr.Value, error) {
	attributeTypes := make([]attr.Type, 0, len(value))
	elements := make([]attr.Value, 0, len(value))

	for _, element := range value {
		dynamicValue, err := ValueFromGo(element)
		if err != nil {
			return nil, err
		}
		attributeTypes = append(attributeTypes, types.DynamicType)
		elements = append(elements, dynamicValue)
	}

	tupleValue, diags := types.TupleValue(attributeTypes, elements)
	if diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return tupleValue, nil
}

func listValueFromSliceMatching(ctx context.Context, value []any, previous types.List) (attr.Value, error) {
	elementType := previous.ElementType(ctx)
	previousElements := previous.Elements()
	elements := make([]attr.Value, 0, len(value))

	for i, element := range value {
		var previousElement attr.Value
		if i < len(previousElements) {
			previousElement = previousElements[i]
		}
		attributeValue, err := collectionElementValueFromGo(ctx, element, elementType, previousElement)
		if err != nil {
			return nil, err
		}
		elements = append(elements, attributeValue)
	}

	listValue, diags := types.ListValue(elementType, elements)
	if diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return listValue, nil
}

func setValueFromSliceMatching(ctx context.Context, value []any, previous types.Set) (attr.Value, error) {
	elementType := previous.ElementType(ctx)
	elements := make([]attr.Value, 0, len(value))

	for _, element := range value {
		attributeValue, err := collectionElementValueFromGo(ctx, element, elementType, nil)
		if err != nil {
			return nil, err
		}
		elements = append(elements, attributeValue)
	}

	setValue, diags := types.SetValue(elementType, elements)
	if diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return setValue, nil
}

func tupleValueFromSliceMatching(ctx context.Context, value []any, previous types.Tuple) (attr.Value, error) {
	previousElements := previous.Elements()
	attributeTypes := make([]attr.Type, 0, len(value))
	elements := make([]attr.Value, 0, len(value))

	for i, element := range value {
		var previousElement attr.Value
		if i < len(previousElements) {
			previousElement = previousElements[i]
		}
		attributeValue, err := attrValueFromGoMatching(ctx, element, previousElement)
		if err != nil {
			return nil, err
		}
		attributeTypes = append(attributeTypes, attributeValue.Type(ctx))
		elements = append(elements, attributeValue)
	}

	tupleValue, diags := types.TupleValue(attributeTypes, elements)
	if diags.HasError() {
		return nil, errors.New(diags[0].Detail())
	}
	return tupleValue, nil
}

func collectionElementValueFromGo(ctx context.Context, value any, elementType attr.Type, previousElement attr.Value) (attr.Value, error) {
	if value == nil {
		return nullValueForType(ctx, elementType)
	}

	if previousElement != nil {
		attributeValue, err := attrValueFromGoMatching(ctx, value, previousElement)
		if err != nil {
			return nil, err
		}
		return coerceValueToType(ctx, attributeValue, elementType)
	}

	attributeValue, err := attrValueFromGo(value)
	if err != nil {
		return nil, err
	}
	return coerceValueToType(ctx, attributeValue, elementType)
}

func coerceValueToType(ctx context.Context, value attr.Value, valueType attr.Type) (attr.Value, error) {
	if value.Type(ctx).Equal(valueType) {
		return value, nil
	}

	terraformValue, err := value.ToTerraformValue(ctx)
	if err != nil {
		return nil, err
	}

	convertedValue, err := valueType.ValueFromTerraform(ctx, terraformValue)
	if err != nil {
		return nil, err
	}
	return convertedValue, nil
}

func sliceFromValue(value any) ([]any, bool) {
	if sliceValue, ok := value.([]any); ok {
		return sliceValue, true
	}
	if value == nil {
		return nil, false
	}

	reflectValue := reflect.ValueOf(value)
	switch reflectValue.Kind() {
	case reflect.Slice, reflect.Array:
		result := make([]any, 0, reflectValue.Len())
		for i := 0; i < reflectValue.Len(); i++ {
			result = append(result, reflectValue.Index(i).Interface())
		}
		return result, true
	default:
		return nil, false
	}
}

func mapFromValue(value any) (map[string]any, bool) {
	if mapValue, ok := value.(map[string]any); ok {
		return mapValue, true
	}
	if value == nil {
		return nil, false
	}

	reflectValue := reflect.ValueOf(value)
	if reflectValue.Kind() != reflect.Map || reflectValue.Type().Key().Kind() != reflect.String {
		return nil, false
	}

	result := make(map[string]any, reflectValue.Len())
	iter := reflectValue.MapRange()
	for iter.Next() {
		result[iter.Key().String()] = iter.Value().Interface()
	}
	return result, true
}

func numberValueFromGo(value any) (types.Number, error) {
	switch typed := value.(type) {
	case *big.Float:
		return types.NumberValue(typed), nil
	case int:
		return types.NumberValue(new(big.Float).SetInt64(int64(typed))), nil
	case int8:
		return types.NumberValue(new(big.Float).SetInt64(int64(typed))), nil
	case int16:
		return types.NumberValue(new(big.Float).SetInt64(int64(typed))), nil
	case int32:
		return types.NumberValue(new(big.Float).SetInt64(int64(typed))), nil
	case int64:
		return types.NumberValue(new(big.Float).SetInt64(typed)), nil
	case uint:
		return types.NumberValue(new(big.Float).SetUint64(uint64(typed))), nil
	case uint8:
		return types.NumberValue(new(big.Float).SetUint64(uint64(typed))), nil
	case uint16:
		return types.NumberValue(new(big.Float).SetUint64(uint64(typed))), nil
	case uint32:
		return types.NumberValue(new(big.Float).SetUint64(uint64(typed))), nil
	case uint64:
		return types.NumberValue(new(big.Float).SetUint64(typed)), nil
	case float64:
		return types.NumberValue(big.NewFloat(typed)), nil
	case float32:
		return types.NumberValue(big.NewFloat(float64(typed))), nil
	default:
		return types.NumberUnknown(), fmt.Errorf("unsupported number value type %T", value)
	}
}

func nullValueForType(ctx context.Context, attributeType attr.Type) (attr.Value, error) {
	return attributeType.ValueFromTerraform(ctx, tftypes.NewValue(attributeType.TerraformType(ctx), nil))
}

func numberToGo(value *big.Float) (any, error) {
	if _, accuracy := value.Int(nil); accuracy == big.Exact {
		if intValue, accuracy := value.Int64(); accuracy == big.Exact {
			return intValue, nil
		}

		if value.Sign() >= 0 {
			if uintValue, accuracy := value.Uint64(); accuracy == big.Exact {
				return uintValue, nil
			}
		}

		return nil, fmt.Errorf("integer number %s is outside supported int64/uint64 range", value.Text('f', -1))
	}

	floatValue, _ := value.Float64()
	if math.IsInf(floatValue, 0) {
		return nil, fmt.Errorf("number %s is outside supported float64 range", value.Text('g', -1))
	}
	return floatValue, nil
}
