package functions

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.ytsaurus.tech/yt/go/yson"
	"go.ytsaurus.tech/yt/go/yson/yson2json"

	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

var (
	_ function.Function = &ysonEncodeFunction{}
	_ function.Function = &ysonDecodeFunction{}
)

type ysonEncodeFunction struct {
	name    string
	summary string
	format  yson.Format
}

type ysonDecodeFunction struct{}

func NewYSONEncodePrettyFunction() function.Function {
	return newYSONEncodeFunction(
		"ysonencode_pretty",
		"Encodes a Terraform value as pretty YSON.",
		yson.FormatPretty,
	)
}

func NewYSONEncodeTextFunction() function.Function {
	return newYSONEncodeFunction(
		"ysonencode_text",
		"Encodes a Terraform value as compact YSON text.",
		yson.FormatText,
	)
}

func newYSONEncodeFunction(name string, summary string, format yson.Format) function.Function {
	return &ysonEncodeFunction{
		name:    name,
		summary: summary,
		format:  format,
	}
}

func NewYSONDecodeFunction() function.Function {
	return &ysonDecodeFunction{}
}

func (f *ysonEncodeFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = f.name
}

func (f *ysonEncodeFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Parameters: []function.Parameter{
			function.DynamicParameter{
				Name:           "value",
				AllowNullValue: true,
				Description:    "Terraform value to encode.",
			},
		},
		Return:  function.StringReturn{},
		Summary: f.summary,
	}
}

func (f *ysonEncodeFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var value types.Dynamic
	resp.Error = req.Arguments.Get(ctx, &value)
	if resp.Error != nil {
		return
	}

	goValue, err := terraformDynamicToGo(ctx, value)
	if err != nil {
		resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf("Error converting value: %s", err))
		return
	}

	encoded, err := encodeYSON(goValue, f.format)
	if err != nil {
		resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf("Error encoding YSON: %s", err))
		return
	}

	resp.Error = function.ConcatFuncErrors(resp.Error, resp.Result.Set(ctx, string(encoded)))
}

func (f *ysonDecodeFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = "ysondecode"
}

func (f *ysonDecodeFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Parameters: []function.Parameter{
			function.StringParameter{
				Name:        "value",
				Description: "YSON representation to decode.",
			},
		},
		Return:              function.DynamicReturn{},
		Summary:             "Decodes a YSON representation into a Terraform value. YSON values with attributes decode to objects with $attributes and $value keys.",
		MarkdownDescription: "YSON values with attributes decode to objects with `$attributes` and `$value` keys.",
	}
}

func (f *ysonDecodeFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var input string
	resp.Error = req.Arguments.Get(ctx, &input)
	if resp.Error != nil {
		return
	}

	var goValue any
	if err := yson.Unmarshal([]byte(input), &goValue); err != nil {
		resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf("Error decoding YSON: %s", err))
		return
	}

	normalizedValue := normalizeYSONValue(goValue)

	terraformValue := types.DynamicNull()
	if normalizedValue != nil {
		var err error
		terraformValue, err = dynamic.ValueFromGo(normalizedValue)
		if err != nil {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf("Error converting YSON value: %s", err))
			return
		}
	}

	resp.Error = function.ConcatFuncErrors(resp.Error, resp.Result.Set(ctx, terraformValue))
}

func terraformDynamicToGo(ctx context.Context, value types.Dynamic) (any, error) {
	if value.IsUnknown() {
		return nil, fmt.Errorf("unknown values are not supported")
	}

	terraformValue, err := value.ToTerraformValue(ctx)
	if err != nil {
		return nil, err
	}

	return dynamic.ToGo(terraformValue)
}

func encodeYSON(value any, format yson.Format) ([]byte, error) {
	jsonValue, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}

	rawMessage := yson2json.RawMessage{
		JSON:      jsonValue,
		UseInt64:  true,
		UseUint64: true,
	}

	return yson.MarshalFormat(rawMessage, format)
}

func normalizeYSONValue(value any) any {
	switch typed := value.(type) {
	case *yson.ValueWithAttrs:
		return map[string]any{
			"$attributes": normalizeYSONValue(typed.Attrs),
			"$value":      normalizeYSONValue(typed.Value),
		}
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, element := range typed {
			result[key] = normalizeYSONValue(element)
		}
		return result
	case []any:
		result := make([]any, 0, len(typed))
		for _, element := range typed {
			result = append(result, normalizeYSONValue(element))
		}
		return result
	default:
		return value
	}
}
