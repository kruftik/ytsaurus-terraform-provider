package objectschema

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestIDRequiresReplacement(t *testing.T) {
	ctx := context.Background()

	var schemaResponse resource.SchemaResponse
	NewObjectSchemaResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)

	idAttribute, ok := schemaResponse.Schema.Attributes["id"].(schema.StringAttribute)
	if !ok {
		t.Fatalf("expected id to be a string attribute, got %T", schemaResponse.Schema.Attributes["id"])
	}

	if !stringPlanModifiersRequireReplacement(ctx, idAttribute.PlanModifiers) {
		t.Fatal("expected id changes to require replacement")
	}
}

func stringPlanModifiersRequireReplacement(ctx context.Context, modifiers []planmodifier.String) bool {
	testSchema := schema.Schema{
		Attributes: map[string]schema.Attribute{
			"testattr": schema.StringAttribute{},
		},
	}

	request := planmodifier.StringRequest{
		Plan:       testPlan(ctx, testSchema, types.StringValue("new")),
		PlanValue:  types.StringValue("new"),
		State:      testState(ctx, testSchema, types.StringValue("old")),
		StateValue: types.StringValue("old"),
	}

	for _, modifier := range modifiers {
		response := &planmodifier.StringResponse{PlanValue: request.PlanValue}
		modifier.PlanModifyString(ctx, request, response)
		if response.RequiresReplace {
			return true
		}
	}
	return false
}

func testPlan(ctx context.Context, testSchema schema.Schema, value types.String) tfsdk.Plan {
	terraformValue, err := value.ToTerraformValue(ctx)
	if err != nil {
		panic(err)
	}

	return tfsdk.Plan{
		Schema: testSchema,
		Raw: tftypes.NewValue(
			testSchema.Type().TerraformType(ctx),
			map[string]tftypes.Value{"testattr": terraformValue},
		),
	}
}

func testState(ctx context.Context, testSchema schema.Schema, value types.String) tfsdk.State {
	terraformValue, err := value.ToTerraformValue(ctx)
	if err != nil {
		panic(err)
	}

	return tfsdk.State{
		Schema: testSchema,
		Raw: tftypes.NewValue(
			testSchema.Type().TerraformType(ctx),
			map[string]tftypes.Value{"testattr": terraformValue},
		),
	}
}
