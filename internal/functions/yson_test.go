package functions

import (
	"context"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	frameworkfunction "github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

func TestYSONEncodePrettyFunction(t *testing.T) {
	value := types.DynamicValue(types.ObjectValueMust(
		map[string]attr.Type{
			"enabled": types.DynamicType,
			"name":    types.DynamicType,
			"values":  types.DynamicType,
		},
		map[string]attr.Value{
			"enabled": types.DynamicValue(types.BoolValue(true)),
			"name":    types.DynamicValue(types.StringValue("example")),
			"values": types.DynamicValue(types.TupleValueMust(
				[]attr.Type{types.DynamicType, types.DynamicType},
				[]attr.Value{
					types.DynamicValue(types.NumberValue(new(big.Float).SetInt64(1))),
					types.DynamicNull(),
				},
			)),
		},
	))

	got := runStringFunction(t, NewYSONEncodePrettyFunction(), value)

	for _, fragment := range []string{
		"{\n",
		"enabled=%true;",
		"name=example;",
		"values=[\n",
		"1;",
		"#;",
	} {
		if !strings.Contains(got, fragment) {
			t.Fatalf("expected %q to contain %q", got, fragment)
		}
	}
}

func TestYSONEncodeTextFunction(t *testing.T) {
	value := types.DynamicValue(types.TupleValueMust(
		[]attr.Type{types.DynamicType, types.DynamicType},
		[]attr.Value{
			types.DynamicValue(types.NumberValue(new(big.Float).SetInt64(42))),
			types.DynamicNull(),
		},
	))

	got := runStringFunction(t, NewYSONEncodeTextFunction(), value)
	want := `[42;#;]`

	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestYSONDecodeFunction(t *testing.T) {
	got := runDynamicFunction(t, NewYSONDecodeFunction(), types.StringValue(`<type=sample;>[42;#;]`))

	goValue, managed, diags := dynamic.ValueToGo(context.Background(), got)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !managed {
		t.Fatal("expected decoded value to be managed")
	}

	want := map[string]any{
		"$attributes": map[string]any{"type": "sample"},
		"$value":      []any{int64(42), nil},
	}
	if !reflect.DeepEqual(goValue, want) {
		t.Fatalf("expected %#v, got %#v", want, goValue)
	}
}

func TestYSONDecodeFunctionSupportsEntity(t *testing.T) {
	got := runDynamicFunction(t, NewYSONDecodeFunction(), types.StringValue(`#`))

	if !got.IsNull() {
		t.Fatalf("expected entity to decode as Terraform null, got %s", got.String())
	}
}

func TestYSONEncodePrettyFunctionSupportsTopLevelNull(t *testing.T) {
	got := runStringFunction(t, NewYSONEncodePrettyFunction(), types.DynamicNull())

	if got != "#" {
		t.Fatalf("expected top-level null to encode as #, got %q", got)
	}
}

func TestYSONEncodePrettyFunctionRejectsUnknownValue(t *testing.T) {
	err := runFunctionExpectError(t, NewYSONEncodePrettyFunction(), types.DynamicUnknown())
	if err == nil {
		t.Fatal("expected function error")
	}
	if !strings.Contains(err.Error(), "unknown values are not supported") {
		t.Fatalf("expected unknown value error, got %s", err)
	}
}

func TestYSONDecodeFunctionRejectsInvalidYSON(t *testing.T) {
	err := runFunctionExpectError(t, NewYSONDecodeFunction(), types.StringValue("{"))
	if err == nil {
		t.Fatal("expected function error")
	}
	if !strings.Contains(err.Error(), "Error decoding YSON") {
		t.Fatalf("expected decode error, got %s", err)
	}
}

func runStringFunction(t *testing.T, f frameworkfunction.Function, arg attr.Value) string {
	t.Helper()

	result := runFunction(t, f, arg)
	stringResult, ok := result.(types.String)
	if !ok {
		t.Fatalf("expected string result, got %T", result)
	}
	return stringResult.ValueString()
}

func runDynamicFunction(t *testing.T, f frameworkfunction.Function, arg attr.Value) types.Dynamic {
	t.Helper()

	result := runFunction(t, f, arg)
	dynamicResult, ok := result.(types.Dynamic)
	if !ok {
		t.Fatalf("expected dynamic result, got %T", result)
	}
	return dynamicResult
}

func runFunction(t *testing.T, f frameworkfunction.Function, arg attr.Value) attr.Value {
	t.Helper()

	runResponse := runFunctionResponse(t, f, arg)
	if runResponse.Error != nil {
		t.Fatalf("unexpected function error: %s", runResponse.Error)
	}

	return runResponse.Result.Value()
}

func runFunctionExpectError(t *testing.T, f frameworkfunction.Function, arg attr.Value) *frameworkfunction.FuncError {
	t.Helper()

	runResponse := runFunctionResponse(t, f, arg)
	return runResponse.Error
}

func runFunctionResponse(t *testing.T, f frameworkfunction.Function, arg attr.Value) frameworkfunction.RunResponse {
	t.Helper()

	ctx := context.Background()

	var definitionResponse frameworkfunction.DefinitionResponse
	f.Definition(ctx, frameworkfunction.DefinitionRequest{}, &definitionResponse)
	if definitionResponse.Diagnostics.HasError() {
		t.Fatalf("unexpected definition diagnostics: %v", definitionResponse.Diagnostics)
	}

	result, err := definitionResponse.Definition.Return.NewResultData(ctx)
	if err != nil {
		t.Fatalf("unexpected result data error: %s", err)
	}

	runResponse := frameworkfunction.RunResponse{Result: result}
	f.Run(ctx, frameworkfunction.RunRequest{
		Arguments: frameworkfunction.NewArgumentsData([]attr.Value{arg}),
	}, &runResponse)

	return runResponse
}
