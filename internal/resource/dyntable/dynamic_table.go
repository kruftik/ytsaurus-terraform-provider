package dyntable

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/migrate"
	ytschema "go.ytsaurus.tech/yt/go/schema"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/cypressnode"
	"terraform-provider-ytsaurus/internal/resource/dynamic"
)

type dynamicTableResource struct {
	client yt.Client
}

var (
	_ resource.Resource                = &dynamicTableResource{}
	_ resource.ResourceWithConfigure   = &dynamicTableResource{}
	_ resource.ResourceWithImportState = &dynamicTableResource{}
)

type DynamicTableModel struct {
	ID          types.String  `tfsdk:"id"`
	Path        types.String  `tfsdk:"path"`
	Account     types.String  `tfsdk:"account"`
	ACL         types.List    `tfsdk:"acl"`
	Mounted     types.Bool    `tfsdk:"mounted"`
	TableSchema *SchemaModel  `tfsdk:"schema"`
	Attributes  types.Dynamic `tfsdk:"attributes"`
}

func NewDynamicTableResource() resource.Resource {
	return &dynamicTableResource{}
}

func (r *dynamicTableResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dynamic_table"
}

func (r *dynamicTableResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = cypressnode.Schema(map[string]schema.Attribute{
		"mounted": schema.BoolAttribute{
			Optional:    true,
			Computed:    true,
			Default:     booldefault.StaticBool(true),
			Description: "Desired mount state of the table. Mount/unmount operations wait for completion. True by default.",
		},
		"schema": schema.SingleNestedAttribute{
			Required:    true,
			Description: "Table schema. Schema changes are applied in place via AlterTable (unmount -> alter -> remount when mounted); incompatible changes fail without recreating the table.",
			Attributes: map[string]schema.Attribute{
				"strict": schema.BoolAttribute{
					Optional:    true,
					Computed:    true,
					Default:     booldefault.StaticBool(true),
					Description: "Whether the schema is strict. True by default.",
				},
				"unique_keys": schema.BoolAttribute{
					Optional:    true,
					Computed:    true,
					Default:     booldefault.StaticBool(false),
					Description: "Whether key columns form a unique key. False by default.",
				},
				"columns": schema.ListNestedAttribute{
					Required:    true,
					Description: "Table columns, in order.",
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"name": schema.StringAttribute{
								Required:    true,
								Description: "Column name.",
							},
							"type": schema.StringAttribute{
								Required:    true,
								Description: "Column type, e.g. int64, uint64, string, double, boolean, any.",
							},
							"key": schema.BoolAttribute{
								Optional:    true,
								Computed:    true,
								Default:     booldefault.StaticBool(false),
								Description: "Whether this is a key (sorted) column. False by default.",
							},
							"sort_order": schema.StringAttribute{
								Optional: true,
								Computed: true,
								Default:  stringdefault.StaticString("ascending"),
								Validators: []validator.String{
									stringvalidator.OneOf("ascending", "descending"),
								},
								Description: "Sort order for key columns: ascending (default) or descending. Ignored when key = false.",
							},
							"required": schema.BoolAttribute{
								Optional:    true,
								Computed:    true,
								Default:     booldefault.StaticBool(false),
								Description: "Whether the column value is required. False by default.",
							},
							"expression": schema.StringAttribute{
								Optional:    true,
								Description: "Expression for computed columns.",
							},
							"aggregate": schema.StringAttribute{
								Optional:    true,
								Description: "Aggregate function for aggregate columns.",
							},
							"lock": schema.StringAttribute{
								Optional:    true,
								Description: "Lock group name.",
							},
							"group": schema.StringAttribute{
								Optional:    true,
								Description: "Column group name.",
							},
						},
					},
				},
			},
		},
		"attributes": schema.DynamicAttribute{
			Optional:    true,
			Description: "Arbitrary table attributes (YSON map), e.g. optimize_for, commit_ordering, compression_codec, tablet_cell_bundle, static_export_config. Set at creation and kept in sync afterwards; keys removed from the config are removed from the table (removing built-in attributes may fail). Omitted or top-level null means unmanaged: the table's attributes are left untouched. Removing all managed keys requires an explicit empty object {}. Reserved keys: path, account, acl, schema, dynamic, terraform_resource.",
		},
	})
	resp.Schema.MarkdownDescription = "Manages a YTsaurus dynamic table: schema, arbitrary attributes and mount state.\n\n" +
		"Schema changes are applied **in place** via `alter_table`: the provider unmounts the table if needed, alters the schema and brings the table back to the desired mount state. The table is never destroyed and recreated on schema changes, so the data survives. Incompatible schema changes fail with the YT error.\n\n" +
		"The `attributes` map manages only the keys present in configuration; removed keys are removed from the table. Omitted or top-level `null` `attributes` means unmanaged: the table's attributes are left untouched. Removing all managed keys requires an explicit empty object `{}`."
}

func (r *dynamicTableResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	r.client = req.ProviderData.(yt.Client)
}

func (r *dynamicTableResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan DynamicTableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	attrs, _, diags := r.userAttributes(ctx, plan.Attributes)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	createAttrs := map[string]interface{}{
		"dynamic": true,
		"schema":  toYTSchema(*plan.TableSchema),
	}
	for k, v := range attrs {
		createAttrs[k] = v
	}

	commonState, createDiags := cypressnode.Create(ctx, r.client, "dynamic_table", yt.NodeTable, plan.commonModel(), createAttrs)
	resp.Diagnostics.Append(createDiags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if plan.Mounted.ValueBool() {
		mount := func(ctx context.Context) error {
			return migrate.MountAndWait(ctx, r.client, ypath.Path(plan.Path.ValueString()))
		}
		if err := mountCreatedTable(ctx, r.client, mount, commonState.ID.ValueString(), plan.Path.ValueString()); err != nil {
			resp.Diagnostics.AddError(
				"Error mounting dynamic_table",
				fmt.Sprintf("Could not mount created dynamic table %q, unexpected error: %q", plan.Path.ValueString(), err.Error()),
			)
			return
		}
	}

	state := plan
	state.ID = commonState.ID
	state.Account = commonState.Account
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *dynamicTableResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state DynamicTableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	commonState, exists, diags := cypressnode.Read(ctx, r.client, "dynamic_table", state.commonModel())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !exists {
		resp.State.RemoveResource(ctx)
		return
	}

	idPath := ypath.Path("#" + state.ID.ValueString())

	var ytSchema ytschema.Schema
	if err := r.client.GetNode(ctx, idPath.Attr("schema"), &ytSchema, nil); err != nil {
		resp.Diagnostics.AddError(
			"Error reading dynamic_table @schema",
			fmt.Sprintf("Could not read %q, unexpected error: %q", idPath.Attr("schema").String(), err.Error()),
		)
		return
	}

	expectedTabletState, err := r.expectedTabletState(ctx, idPath)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading dynamic_table @expected_tablet_state",
			fmt.Sprintf("Could not read %q, unexpected error: %q", idPath.Attr("expected_tablet_state").String(), err.Error()),
		)
		return
	}

	next := state
	next.ID = commonState.ID
	next.Path = commonState.Path
	next.Account = commonState.Account
	next.ACL = commonState.ACL
	tableSchema := fromYTSchema(ytSchema)
	next.TableSchema = &tableSchema
	next.Mounted = types.BoolValue(expectedTabletState == "mounted")

	if !state.Attributes.IsNull() {
		prior, managed, attrDiags := dynamic.MapToGo(ctx, state.Attributes)
		resp.Diagnostics.Append(attrDiags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if managed {
			current, err := readManagedAttributes(ctx, r.client, idPath, prior)
			if err != nil {
				resp.Diagnostics.AddError(
					"Error reading dynamic_table attributes",
					fmt.Sprintf("Could not read managed attributes of %q, unexpected error: %q", idPath.String(), err.Error()),
				)
				return
			}
			value, valueDiags := dynamic.MapValueFromGo(current, state.Attributes)
			resp.Diagnostics.Append(valueDiags...)
			if resp.Diagnostics.HasError() {
				return
			}
			next.Attributes = value
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *dynamicTableResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan DynamicTableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state DynamicTableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	planAttrs, planManaged, diags := r.userAttributes(ctx, plan.Attributes)
	resp.Diagnostics.Append(diags...)
	stateAttrs, _, stateDiags := r.userAttributes(ctx, state.Attributes)
	resp.Diagnostics.Append(stateDiags...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := ypath.Path(state.Path.ValueString())
	idPath := ypath.Path("#" + state.ID.ValueString())

	// 1. Schema migration: unmount (if mounted) -> alter. Remounting is left
	// to the mount reconciliation step below.
	planSchema := toYTSchema(*plan.TableSchema)
	stateSchema := toYTSchema(*state.TableSchema)
	if !planSchema.Equal(stateSchema) {
		expectedTabletState, err := r.expectedTabletState(ctx, idPath)
		if err != nil {
			resp.Diagnostics.AddError(
				"Error updating dynamic_table",
				fmt.Sprintf("Could not read @expected_tablet_state of %q, unexpected error: %q", p.String(), err.Error()),
			)
			return
		}
		if expectedTabletState == "mounted" {
			if err := migrate.UnmountAndWait(ctx, r.client, p); err != nil {
				resp.Diagnostics.AddError(
					"Error updating dynamic_table",
					fmt.Sprintf("Could not unmount %q before altering schema, unexpected error: %q", p.String(), err.Error()),
				)
				return
			}
		}
		if err := r.client.AlterTable(ctx, p, &yt.AlterTableOptions{Schema: &planSchema}); err != nil {
			resp.Diagnostics.AddError(
				"Error altering dynamic_table schema",
				fmt.Sprintf("Could not alter %q, unexpected error: %q. The table was NOT recreated; revert the schema change or fix it to be alter-compatible.", p.String(), err.Error()),
			)
			return
		}
	}

	// 2. account + acl — only when changed: YT rejects setting @account on a
	// mounted dynamic table ("cannot change storage parameters since not all
	// tablets are unmounted"), so a no-op re-set would break every update.
	if needsCommonUpdate(plan, state) {
		resp.Diagnostics.Append(cypressnode.Update(ctx, r.client, "dynamic_table", state.commonModel(), plan.commonModel(), nil)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	// 3. User attributes: set added/changed, remove deleted. A null plan value
	// means unmanaged — leave the table's attributes untouched; removing all
	// managed keys requires an explicit empty object.
	if planManaged {
		toSet, toRemove := diffAttributes(stateAttrs, planAttrs)
		for k, v := range toSet {
			if err := r.client.SetNode(ctx, idPath.Attr(k), v, nil); err != nil {
				resp.Diagnostics.AddError(
					"Error updating dynamic_table attributes",
					fmt.Sprintf("Could not set %q, unexpected error: %q", idPath.Attr(k).String(), err.Error()),
				)
				return
			}
		}
		for _, k := range toRemove {
			if err := r.client.RemoveNode(ctx, idPath.Attr(k), nil); err != nil {
				resp.Diagnostics.AddError(
					"Error updating dynamic_table attributes",
					fmt.Sprintf("Could not remove attribute %q (built-in attributes cannot be removed; restore the key in the config instead), unexpected error: %q", idPath.Attr(k).String(), err.Error()),
				)
				return
			}
		}
	}

	// 4. Mount reconciliation (also remounts after a schema alter).
	expectedTabletState, err := r.expectedTabletState(ctx, idPath)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating dynamic_table",
			fmt.Sprintf("Could not read @expected_tablet_state of %q, unexpected error: %q", p.String(), err.Error()),
		)
		return
	}
	switch mountAction(expectedTabletState, plan.Mounted.ValueBool()) {
	case "mount":
		if err := migrate.MountAndWait(ctx, r.client, p); err != nil {
			resp.Diagnostics.AddError(
				"Error mounting dynamic_table",
				fmt.Sprintf("Could not mount %q, unexpected error: %q", p.String(), err.Error()),
			)
			return
		}
	case "unmount":
		if err := migrate.UnmountAndWait(ctx, r.client, p); err != nil {
			resp.Diagnostics.AddError(
				"Error unmounting dynamic_table",
				fmt.Sprintf("Could not unmount %q, unexpected error: %q", p.String(), err.Error()),
			)
			return
		}
	}

	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *dynamicTableResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state DynamicTableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(cypressnode.Delete(ctx, r.client, "dynamic_table", state.ID.ValueString())...)
}

func (r *dynamicTableResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cypressnode.ImportState(ctx, r.client, "dynamic_table", req, resp)
}

// userAttributes converts the attributes value to a Go map and validates it.
// A null value is unmanaged: it yields an empty map and managed = false.
func (r *dynamicTableResource) userAttributes(ctx context.Context, value types.Dynamic) (map[string]any, bool, diag.Diagnostics) {
	attrs, managed, diags := dynamic.MapToGo(ctx, value)
	if diags.HasError() {
		return nil, false, diags
	}
	if !managed {
		return map[string]any{}, false, diags
	}
	if err := validateAttributeKeys(attrs); err != nil {
		diags.AddError("Invalid attributes", err.Error())
		return nil, false, diags
	}
	return attrs, true, diags
}

// needsCommonUpdate reports whether account or ACL changed and must be pushed
// to the cluster. Changing the account of a mounted dynamic table requires
// unmounting it first (mounted = false), as YT treats it as a storage parameter.
func needsCommonUpdate(plan, state DynamicTableModel) bool {
	return !plan.Account.Equal(state.Account) || !plan.ACL.Equal(state.ACL)
}

func (r *dynamicTableResource) expectedTabletState(ctx context.Context, idPath ypath.Path) (string, error) {
	var expectedTabletState string
	err := r.client.GetNode(ctx, idPath.Attr("expected_tablet_state"), &expectedTabletState, nil)
	return expectedTabletState, err
}

func (m DynamicTableModel) commonModel() cypressnode.Model {
	return cypressnode.Model{
		ID:      m.ID,
		Path:    m.Path,
		Account: m.Account,
		ACL:     m.ACL,
	}
}
