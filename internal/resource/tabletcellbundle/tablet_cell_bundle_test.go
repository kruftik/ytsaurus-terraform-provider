package tabletcellbundle

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/ytsaurus"
)

func TestTabletCellBundleSchemaIncludesResourceLimits(t *testing.T) {
	r := NewTabletCellBundleResource()

	var resp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &resp)

	attr, ok := resp.Schema.Attributes["resource_limits"]
	if !ok {
		t.Fatal("schema is missing resource_limits")
	}

	resourceLimits, ok := attr.(schema.SingleNestedAttribute)
	if !ok {
		t.Fatalf("resource_limits has type %T, want schema.SingleNestedAttribute", attr)
	}

	for _, name := range []string{"tablet_count", "tablet_static_memory"} {
		if _, ok := resourceLimits.Attributes[name]; !ok {
			t.Fatalf("resource_limits is missing %s", name)
		}
	}
}

func TestTabletCellBundleResourceLimitsRoundTrip(t *testing.T) {
	ytBundle := ytsaurus.TabletCellBundle{
		ID:   "bundle-id",
		Name: "bundle",
		ResourceLimits: &ytsaurus.TabletCellBundleResourceLimits{
			TabletCount:        10,
			TabletStaticMemory: 20,
		},
	}

	model := toTabletCellBundleModel(ytBundle)
	if model.ResourceLimits == nil {
		t.Fatal("ResourceLimits is nil")
	}

	if got, want := model.ResourceLimits.TabletCount.ValueInt64(), int64(10); got != want {
		t.Fatalf("TabletCount = %d, want %d", got, want)
	}

	if got, want := model.ResourceLimits.TabletStaticMemory.ValueInt64(), int64(20); got != want {
		t.Fatalf("TabletStaticMemory = %d, want %d", got, want)
	}

	roundTrip, diags := toYTsaurusTabletCellBundle(model)
	if diags.HasError() {
		t.Fatalf("toYTsaurusTabletCellBundle returned diagnostics: %v", diags)
	}
	if roundTrip.ResourceLimits == nil {
		t.Fatal("round-trip ResourceLimits is nil")
	}
	if got, want := roundTrip.ResourceLimits.TabletCount, int64(10); got != want {
		t.Fatalf("round-trip TabletCount = %d, want %d", got, want)
	}
	if got, want := roundTrip.ResourceLimits.TabletStaticMemory, int64(20); got != want {
		t.Fatalf("round-trip TabletStaticMemory = %d, want %d", got, want)
	}
}

func TestTabletCellBundleNameRequiresReplacement(t *testing.T) {
	ctx := context.Background()

	var schemaResponse resource.SchemaResponse
	NewTabletCellBundleResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)

	nameAttribute, ok := schemaResponse.Schema.Attributes["name"].(schema.StringAttribute)
	if !ok {
		t.Fatalf("expected name to be a string attribute, got %T", schemaResponse.Schema.Attributes["name"])
	}

	if !stringPlanModifiersRequireReplacement(ctx, nameAttribute.PlanModifiers) {
		t.Fatal("expected name changes to require replacement")
	}
}

func TestPreserveUnmanagedResourceLimits(t *testing.T) {
	remoteState := TabletCellBundleModel{
		ResourceLimits: &TabletCellBundleResourceLimitsModel{
			TabletCount:        types.Int64Value(10),
			TabletStaticMemory: types.Int64Value(20),
		},
	}

	priorState := TabletCellBundleModel{}
	preserveUnmanagedResourceLimits(&remoteState, priorState)

	if remoteState.ResourceLimits != nil {
		t.Fatal("expected unmanaged resource_limits to stay absent")
	}
}

func TestCreateTabletCellsCleansUpCreatedObjectsOnFailure(t *testing.T) {
	cellCreateErr := errors.New("cell create failed")
	cellID := testNodeID(t, "11111111-1111-1111-1111-111111111111")
	bundleID := testNodeID(t, "22222222-2222-2222-2222-222222222222")
	client := &fakeTabletCellBundleClient{
		createIDs:    []yt.NodeID{cellID},
		createErrAt:  1,
		createErr:    cellCreateErr,
		removeErrors: map[string]error{},
	}

	err := createTabletCellsWithCleanup(context.Background(), client, "bundle", bundleID, 2)
	if !errors.Is(err, cellCreateErr) {
		t.Fatalf("expected %v, got %v", cellCreateErr, err)
	}

	wantRemoved := []string{
		fmt.Sprint(cellID.YPath()),
		fmt.Sprint(bundleID.YPath()),
	}
	if fmt.Sprint(client.removePaths) != fmt.Sprint(wantRemoved) {
		t.Fatalf("removed paths = %#v, want %#v", client.removePaths, wantRemoved)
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

func testNodeID(t *testing.T, value string) yt.NodeID {
	t.Helper()

	var id yt.NodeID
	if err := id.UnmarshalText([]byte(value)); err != nil {
		t.Fatalf("invalid node id %q: %v", value, err)
	}
	return id
}

type fakeTabletCellBundleClient struct {
	createIDs    []yt.NodeID
	createErrAt  int
	createErr    error
	createCalls  int
	removePaths  []string
	removeErrors map[string]error
}

func (c *fakeTabletCellBundleClient) CreateObject(_ context.Context, _ yt.NodeType, _ *yt.CreateObjectOptions) (yt.NodeID, error) {
	if c.createErr != nil && c.createCalls == c.createErrAt {
		c.createCalls++
		return yt.NodeID{}, c.createErr
	}
	if c.createCalls >= len(c.createIDs) {
		return yt.NodeID{}, fmt.Errorf("missing create id for call %d", c.createCalls)
	}
	id := c.createIDs[c.createCalls]
	c.createCalls++
	return id, nil
}

func (c *fakeTabletCellBundleClient) RemoveNode(_ context.Context, p ypath.YPath, _ *yt.RemoveNodeOptions) error {
	path := fmt.Sprint(p)
	c.removePaths = append(c.removePaths, path)
	return c.removeErrors[path]
}
