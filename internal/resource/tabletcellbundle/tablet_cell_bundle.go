package tabletcellbundle

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/ytsaurus"
)

const (
	defaultChangelogWriteQuorum            = 2
	defaultChangelogReadQuorum             = 2
	defaultChangelogReplicationFactor      = 3
	defaultSnapshotReplicationFactor       = 3
	defaultMaxReplicationFactor            = 20
	defaultPreferLocalHostForDynamicTables = true
	tabletCellBundleOperationTimeout       = 2 * time.Minute
	tabletCellBundlePollInterval           = 1 * time.Second

	// FIXME!
	nodeTabletCell yt.NodeType = "tablet_cell"
)

type tabletCellBundleResource struct {
	client yt.Client
}

type TabletCellBundleOptionsModel struct {
	ChangelogAccount           types.String `tfsdk:"changelog_account"`
	ChangelogWriteQuorum       types.Int64  `tfsdk:"changelog_write_quorum"`
	ChangelogReadQuorum        types.Int64  `tfsdk:"changelog_read_quorum"`
	ChangelogReplicationFactor types.Int64  `tfsdk:"changelog_replication_factor"`
	ChangelogPrimaryMedium     types.String `tfsdk:"changelog_primary_medium"`
	SnapshotAccount            types.String `tfsdk:"snapshot_account"`
	SnapshotReplicationFactor  types.Int64  `tfsdk:"snapshot_replication_factor"`
	SnapshotPrimaryMedium      types.String `tfsdk:"snapshot_primary_medium"`
}

type TabletCellBundleResourceLimitsModel struct {
	TabletCount        types.Int64 `tfsdk:"tablet_count"`
	TabletStaticMemory types.Int64 `tfsdk:"tablet_static_memory"`
}

func toTabletCellBundleOptionsModel(o *ytsaurus.TabletCellBundleOptions) *TabletCellBundleOptionsModel {
	if o != nil {
		return &TabletCellBundleOptionsModel{
			ChangelogAccount:           types.StringValue(o.ChangelogAccount),
			ChangelogWriteQuorum:       types.Int64Value(o.ChangelogWriteQuorum),
			ChangelogReadQuorum:        types.Int64Value(o.ChangelogReadQuorum),
			ChangelogReplicationFactor: types.Int64Value(o.ChangelogReplicationFactor),
			ChangelogPrimaryMedium:     types.StringValue(o.ChangelogPrimaryMedium),
			SnapshotAccount:            types.StringValue(o.SnapshotAccount),
			SnapshotReplicationFactor:  types.Int64Value(o.SnapshotReplicationFactor),
			SnapshotPrimaryMedium:      types.StringValue(o.SnapshotPrimaryMedium),
		}
	} else {
		return nil
	}
}

func toTabletCellBundleResourceLimitsModel(l *ytsaurus.TabletCellBundleResourceLimits) *TabletCellBundleResourceLimitsModel {
	if l != nil {
		return &TabletCellBundleResourceLimitsModel{
			TabletCount:        types.Int64Value(l.TabletCount),
			TabletStaticMemory: types.Int64Value(l.TabletStaticMemory),
		}
	} else {
		return nil
	}
}

type TabletCellBundleModel struct {
	ID              types.String                         `tfsdk:"id"`
	Name            types.String                         `tfsdk:"name"`
	NodeTagFilter   types.String                         `tfsdk:"node_tag_filter"`
	TabletCellCount types.Int64                          `tfsdk:"tablet_cell_count"`
	ACL             acl.ACLModel                         `tfsdk:"acl"`
	Options         *TabletCellBundleOptionsModel        `tfsdk:"options"`
	ResourceLimits  *TabletCellBundleResourceLimitsModel `tfsdk:"resource_limits"`
}

func toTabletCellBundleModel(b ytsaurus.TabletCellBundle) TabletCellBundleModel {
	bundle := TabletCellBundleModel{
		ID:              types.StringValue(b.ID),
		Name:            types.StringValue(b.Name),
		TabletCellCount: types.Int64Value(b.TabletCellCount),
		ACL:             acl.ToACLModel(b.ACL),
		Options:         toTabletCellBundleOptionsModel(b.Options),
		ResourceLimits:  toTabletCellBundleResourceLimitsModel(b.ResourceLimits),
	}

	if len(b.NodeTagFilter) > 0 {
		bundle.NodeTagFilter = types.StringValue(b.NodeTagFilter)
	} else {
		bundle.NodeTagFilter = types.StringNull()
	}

	return bundle
}

func toYTsaurusTabletCellBundleOptions(o *TabletCellBundleOptionsModel) *ytsaurus.TabletCellBundleOptions {
	if o != nil {
		return &ytsaurus.TabletCellBundleOptions{
			ChangelogAccount:           o.ChangelogAccount.ValueString(),
			ChangelogWriteQuorum:       o.ChangelogWriteQuorum.ValueInt64(),
			ChangelogReadQuorum:        o.ChangelogReadQuorum.ValueInt64(),
			ChangelogReplicationFactor: o.ChangelogReplicationFactor.ValueInt64(),
			ChangelogPrimaryMedium:     o.ChangelogPrimaryMedium.ValueString(),
			SnapshotAccount:            o.SnapshotAccount.ValueString(),
			SnapshotReplicationFactor:  o.SnapshotReplicationFactor.ValueInt64(),
			SnapshotPrimaryMedium:      o.SnapshotPrimaryMedium.ValueString(),
		}
	} else {
		return nil
	}
}

func toYTsaurusTabletCellBundleResourceLimits(l *TabletCellBundleResourceLimitsModel) *ytsaurus.TabletCellBundleResourceLimits {
	if l != nil {
		return &ytsaurus.TabletCellBundleResourceLimits{
			TabletCount:        l.TabletCount.ValueInt64(),
			TabletStaticMemory: l.TabletStaticMemory.ValueInt64(),
		}
	} else {
		return nil
	}
}

func toYTsaurusTabletCellBundle(b TabletCellBundleModel) (ytsaurus.TabletCellBundle, diag.Diagnostics) {
	acl, diags := acl.ToYTsaurusACL(b.ACL)
	return ytsaurus.TabletCellBundle{
		ID:              b.ID.ValueString(),
		Name:            b.Name.ValueString(),
		NodeTagFilter:   b.NodeTagFilter.ValueString(),
		TabletCellCount: b.TabletCellCount.ValueInt64(),
		ACL:             acl,
		Options:         toYTsaurusTabletCellBundleOptions(b.Options),
		ResourceLimits:  toYTsaurusTabletCellBundleResourceLimits(b.ResourceLimits),
	}, diags
}

var (
	_ resource.Resource                = &tabletCellBundleResource{}
	_ resource.ResourceWithConfigure   = &tabletCellBundleResource{}
	_ resource.ResourceWithImportState = &tabletCellBundleResource{}
)

func NewTabletCellBundleResource() resource.Resource {
	return &tabletCellBundleResource{}
}

func (r *tabletCellBundleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tablet_cell_bundle"
}

func (r *tabletCellBundleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Tablet cell bundles are needed to combine cells on the basis of common settings.\n\n" +
			"Changing `name` replaces the resource. `tablet_cell_count` changes create/remove tablet cells and wait up to 2 minutes. " +
			"Delete force-removes cells, areas, and the bundle. If `resource_limits` is omitted, the provider leaves it unmanaged; " +
			"dropping a previously configured block leaves the last applied limits in place (the builtin attribute cannot be removed).\n\n" +
			"More information:\n" +
			"https://ytsaurus.tech/docs/en/user-guide/dynamic-tables/concepts",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "ObjectID in the YTsaurus cluster, can be found in an object's @id attribute. Import accepts a name or an object ID prefixed with #; values without # are always treated as names.",
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "YTsaurus tablet_cell_bundle name.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"node_tag_filter": schema.StringAttribute{
				Optional: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				Description: "An attribute to select cluster nodes for tablet cells for this bundle.",
			},
			"tablet_cell_count": schema.Int64Attribute{
				Required:    true,
				Description: "Number of cells in a bundle.",
			},
			"acl": schema.ListNestedAttribute{
				Optional:     true,
				NestedObject: acl.ACLSchema,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
				Description: "A list of ACE records. More information: https://ytsaurus.tech/docs/en/user-guide/storage/access-control.",
			},
			"options": schema.SingleNestedAttribute{
				Required:    true,
				Description: "Tablet_cell_bundle configuration options.",
				Attributes: map[string]schema.Attribute{
					"changelog_account": schema.StringAttribute{
						Required: true,
						Validators: []validator.String{
							stringvalidator.LengthAtLeast(1),
						},
						Description: "An account to store tablet_cell_bundle's changelogs.",
					},
					"changelog_write_quorum": schema.Int64Attribute{
						Optional: true,
						Computed: true,
						Default:  int64default.StaticInt64(defaultChangelogWriteQuorum),
						PlanModifiers: []planmodifier.Int64{
							int64planmodifier.UseStateForUnknown(),
						},
						Description: "Minimum number of changelog's replicas to consider the changelog successfully written.",
					},
					"changelog_read_quorum": schema.Int64Attribute{
						Optional: true,
						Computed: true,
						Default:  int64default.StaticInt64(defaultChangelogReadQuorum),
						PlanModifiers: []planmodifier.Int64{
							int64planmodifier.UseStateForUnknown(),
						},
						Description: "Minimum available replica count such that the changelog can be read.",
					},
					"changelog_replication_factor": schema.Int64Attribute{
						Optional: true,
						Computed: true,
						Default:  int64default.StaticInt64(defaultChangelogReplicationFactor),
						PlanModifiers: []planmodifier.Int64{
							int64planmodifier.UseStateForUnknown(),
						},
						Description: "How many replicas should be stored for the changelog.",
					},
					"changelog_primary_medium": schema.StringAttribute{
						Required: true,
						Validators: []validator.String{
							stringvalidator.LengthAtLeast(1),
						},
						Description: "A medium to store the changelog.",
					},
					"snapshot_account": schema.StringAttribute{
						Required: true,
						Validators: []validator.String{
							stringvalidator.LengthAtLeast(1),
						},
						Description: "An account to store tablet_cell_bundle's snapshots.",
					},
					"snapshot_replication_factor": schema.Int64Attribute{
						Optional: true,
						Computed: true,
						Default:  int64default.StaticInt64(defaultSnapshotReplicationFactor),
						PlanModifiers: []planmodifier.Int64{
							int64planmodifier.UseStateForUnknown(),
						},
						Description: "How many replicas should be stored for the snapshot.",
					},
					"snapshot_primary_medium": schema.StringAttribute{
						Required: true,
						Validators: []validator.String{
							stringvalidator.LengthAtLeast(1),
						},
						Description: "A medium to store the snapshot.",
					},
				},
			},
			"resource_limits": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Resource limits for the tablet cell bundle.",
				Attributes: map[string]schema.Attribute{
					"tablet_count": schema.Int64Attribute{
						Required:    true,
						Description: "Number of tablets.",
					},
					"tablet_static_memory": schema.Int64Attribute{
						Required:    true,
						Description: "Memory volume for dynamic tables loaded into memory.",
					},
				},
				PlanModifiers: []planmodifier.Object{
					objectplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *tabletCellBundleResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.client = req.ProviderData.(yt.Client)
}

func (r *tabletCellBundleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan TabletCellBundleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ytTabletCellBundle, diags := toYTsaurusTabletCellBundle(plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	createOptions := &yt.CreateObjectOptions{
		Attributes: map[string]interface{}{
			"name":               ytTabletCellBundle.Name,
			"terraform_resource": true,
			"acl":                ytTabletCellBundle.ACL,
			"options":            ytTabletCellBundle.Options,
		},
	}
	if len(ytTabletCellBundle.NodeTagFilter) > 0 {
		createOptions.Attributes["node_tag_filter"] = ytTabletCellBundle.NodeTagFilter
	}
	if ytTabletCellBundle.ResourceLimits != nil {
		createOptions.Attributes["resource_limits"] = ytTabletCellBundle.ResourceLimits
	}

	id, err := r.client.CreateObject(ctx, yt.NodeTabletCellBundle, createOptions)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating tablet_cell_bundle",
			fmt.Sprintf(
				"Could not create tablet_cell_bundle %q, unexpected error: %q",
				ytTabletCellBundle.Name,
				err.Error(),
			),
		)
		return
	}

	if err := createTabletCellsWithCleanup(ctx, r.client, ytTabletCellBundle.Name, id, ytTabletCellBundle.TabletCellCount); err != nil {
		resp.Diagnostics.AddError(
			"Error creating tablet_cell_bundle",
			fmt.Sprintf(
				"Could not create tablet_cell, unexpected error: %q",
				err.Error(),
			),
		)
		return
	}

	ytTabletCellBundle.ID = id.String()
	resp.Diagnostics.Append(resp.State.Set(ctx, toTabletCellBundleModel(ytTabletCellBundle))...)
}

func (r *tabletCellBundleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var objectID string
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &objectID)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var ytTabletCellBundle ytsaurus.TabletCellBundle
	exists, err := ytsaurus.ObjectExistsByID(ctx, r.client, objectID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading tablet_cell_bundle",
			fmt.Sprintf(
				"Could not check tablet_cell_bundle by id %q, unexpected error: %q",
				objectID,
				err.Error(),
			),
		)
		return
	}
	if !exists {
		resp.State.RemoveResource(ctx)
		return
	}

	if err := ytsaurus.GetObjectByID(ctx, r.client, objectID, &ytTabletCellBundle); err != nil {
		resp.Diagnostics.AddError(
			"Error reading tablet_cell_bundle",
			fmt.Sprintf(
				"Could not read tablet_cell_bundle by id %q, unexpected error: %q",
				objectID,
				err.Error(),
			),
		)
		return
	}

	// FIXME after YT-19060
	var ytTabletCellBundleAreas ytsaurus.TabletCellBundleAreas
	p := ypath.Path(fmt.Sprintf("#%s/@areas", objectID))
	if err := r.client.GetNode(ctx, p, &ytTabletCellBundleAreas, nil); err != nil {
		resp.Diagnostics.AddError(
			"Error reading tablet_cell_bundle",
			fmt.Sprintf(
				"Could not read %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	area, ok := ytTabletCellBundleAreas["default"]
	if !ok {
		ytTabletCellBundle.NodeTagFilter = ""
	} else if len(area.NodeTagFilter) == 0 {
		ytTabletCellBundle.NodeTagFilter = ""
	} else {
		ytTabletCellBundle.NodeTagFilter = area.NodeTagFilter
	}

	state := toTabletCellBundleModel(ytTabletCellBundle)
	var currentState TabletCellBundleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &currentState)...)
	if resp.Diagnostics.HasError() {
		return
	}
	preserveUnmanagedResourceLimits(&state, currentState)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *tabletCellBundleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan TabletCellBundleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	var state TabletCellBundleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ytTabletCellBundlePlan, diags := toYTsaurusTabletCellBundle(plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ytTabletCellBundleState, diags := toYTsaurusTabletCellBundle(state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	attributeUpdates := map[string]interface{}{
		"name":            ytTabletCellBundlePlan.Name,
		"options":         ytTabletCellBundlePlan.Options,
		"node_tag_filter": ytTabletCellBundlePlan.NodeTagFilter,
		"acl":             ytTabletCellBundlePlan.ACL,
	}
	if ytTabletCellBundlePlan.ResourceLimits != nil {
		attributeUpdates["resource_limits"] = ytTabletCellBundlePlan.ResourceLimits
	}

	p := ypath.Path(fmt.Sprintf("#%s", ytTabletCellBundleState.ID))
	for k, v := range attributeUpdates {
		if err := r.client.SetNode(ctx, p.Attr(k), v, nil); err != nil {
			resp.Diagnostics.AddError(
				"Error updating tablet_cell_bundle",
				fmt.Sprintf(
					"Could not set node %q to '%v', unexpected error: %q",
					p.Attr(k).String(),
					v,
					err.Error(),
				),
			)
			return
		}
	}

	// When resource_limits is dropped from the config, the last applied limits
	// are left in place: @resource_limits is a builtin bundle attribute that
	// YT refuses to remove, so the block simply becomes unmanaged again.

	if err := r.updateTabletCellCount(ctx, ytTabletCellBundleState.Name, ytTabletCellBundleState.TabletCellCount, ytTabletCellBundlePlan.TabletCellCount); err != nil {
		resp.Diagnostics.AddError(
			"Error updating tablet_cell_bundle",
			fmt.Sprintf(
				"Could update tablet_cell_count attribute, unexpected error: %q",
				err.Error(),
			),
		)
		return
	}

	ytTabletCellBundlePlan.ID = ytTabletCellBundleState.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, toTabletCellBundleModel(ytTabletCellBundlePlan))...)
}

func (r *tabletCellBundleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state TabletCellBundleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ytTabletCellBundleState, diags := toYTsaurusTabletCellBundle(state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.updateTabletCellCount(ctx, ytTabletCellBundleState.Name, ytTabletCellBundleState.TabletCellCount, 0); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting tablet_cell_bundle",
			fmt.Sprintf(
				"Could delete tablet cells, unexpected error: %q",
				err.Error(),
			),
		)
		return
	}

	var ytTabletCellBundleAreas ytsaurus.TabletCellBundleAreas
	p := ypath.Path(fmt.Sprintf("#%s/@areas", ytTabletCellBundleState.ID))
	if err := r.client.GetNode(ctx, p, &ytTabletCellBundleAreas, nil); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting tablet_cell_bundle",
			fmt.Sprintf(
				"Could not read %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	for _, area := range ytTabletCellBundleAreas {
		p := ypath.Path(fmt.Sprintf("#%s", area.ID))
		if err := r.client.RemoveNode(ctx, p, &yt.RemoveNodeOptions{Force: true}); err != nil {
			resp.Diagnostics.AddError(
				"Error deleting tablet_cell_bundle",
				fmt.Sprintf(
					"Could delete area %q, unexpected error: %q",
					area.ID,
					err.Error(),
				),
			)
			return
		}
	}

	p = ypath.Path(fmt.Sprintf("#%s", ytTabletCellBundleState.ID))
	if err := r.client.RemoveNode(ctx, p, &yt.RemoveNodeOptions{Force: true}); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting tablet_cell_bundle",
			fmt.Sprintf(
				"Could delete tablet_cell_bundle %q, unexpected error: %q",
				p.String(),
				err.Error(),
			),
		)
		return
	}

	timeout := time.NewTimer(tabletCellBundleOperationTimeout)
	defer timeout.Stop()

	ticker := time.NewTicker(tabletCellBundlePollInterval)
	defer ticker.Stop()

	for {
		ok, err := r.client.NodeExists(ctx, p, nil)
		if err != nil {
			resp.Diagnostics.AddError(
				"Error deleting tablet_cell_bundle",
				fmt.Sprintf(
					"Could delete tablet_cell_bundle %q, unexpected error: %q",
					p.String(),
					err.Error(),
				),
			)
			return
		}
		if !ok {
			break
		}

		select {
		case <-ctx.Done():
			resp.Diagnostics.AddError(
				"Error deleting tablet_cell_bundle",
				fmt.Sprintf(
					"Could delete tablet_cell_bundle %q, unexpected error: %q",
					p.String(),
					ctx.Err().Error(),
				),
			)
			return
		case <-timeout.C:
			resp.Diagnostics.AddError(
				"Error deleting tablet_cell_bundle",
				fmt.Sprintf(
					"Timed out waiting for tablet_cell_bundle %q to be deleted.",
					p.String(),
				),
			)
			return
		case <-ticker.C:
		}
	}
}

func (r *tabletCellBundleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	objectID, err := ytsaurus.NamedObjectIDFromImportID(ctx, r.client, ypath.Path("//sys/tablet_cell_bundles"), req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing tablet_cell_bundle", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), objectID)...)
}

type tabletCellBundleCreateCleaner interface {
	CreateObject(ctx context.Context, typ yt.NodeType, options *yt.CreateObjectOptions) (yt.NodeID, error)
	RemoveNode(ctx context.Context, path ypath.YPath, options *yt.RemoveNodeOptions) error
}

func preserveUnmanagedResourceLimits(state *TabletCellBundleModel, currentState TabletCellBundleModel) {
	if currentState.ResourceLimits == nil {
		state.ResourceLimits = nil
	}
}

func createTabletCellsWithCleanup(ctx context.Context, client tabletCellBundleCreateCleaner, bundleName string, bundleID yt.NodeID, count int64) error {
	createOptions := &yt.CreateObjectOptions{
		Attributes: map[string]interface{}{
			"tablet_cell_bundle": bundleName,
		},
	}

	var createdCells []yt.NodeID
	for i := int64(0); i < count; i++ {
		cellID, err := client.CreateObject(ctx, nodeTabletCell, createOptions)
		if err != nil {
			if cleanupErr := cleanupCreatedTabletCellBundle(ctx, client, bundleID, createdCells); cleanupErr != nil {
				return fmt.Errorf("%w; cleanup failed: %v", err, cleanupErr)
			}
			return err
		}
		createdCells = append(createdCells, cellID)
	}

	return nil
}

func cleanupCreatedTabletCellBundle(ctx context.Context, client tabletCellBundleCreateCleaner, bundleID yt.NodeID, cellIDs []yt.NodeID) error {
	var firstErr error
	recordErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	for _, cellID := range cellIDs {
		if err := client.RemoveNode(ctx, cellID.YPath(), &yt.RemoveNodeOptions{Force: true}); err != nil {
			recordErr(fmt.Errorf("could not remove tablet_cell %q: %w", cellID.String(), err))
		}
	}

	if err := client.RemoveNode(ctx, bundleID.YPath(), &yt.RemoveNodeOptions{Force: true}); err != nil {
		recordErr(fmt.Errorf("could not remove tablet_cell_bundle %q: %w", bundleID.String(), err))
	}

	return firstErr
}

func (r *tabletCellBundleResource) updateTabletCellCount(ctx context.Context, bundleName string, current int64, expected int64) error {

	cypressPathToBundle := ypath.Path(fmt.Sprintf("//sys/tablet_cell_bundles/%s", bundleName))

	if expected > current {
		createOptions := &yt.CreateObjectOptions{
			Attributes: map[string]interface{}{
				"tablet_cell_bundle": bundleName,
			},
		}
		for i := 0; i < int(expected-current); i++ {
			_, err := r.client.CreateObject(ctx, nodeTabletCell, createOptions)
			if err != nil {
				return err
			}
		}

	} else {
		var tabletCellIDs []string
		if err := r.client.GetNode(ctx, cypressPathToBundle.Attr("tablet_cell_ids"), &tabletCellIDs, nil); err != nil {
			return err
		}

		cellsToRemove := int(current - expected)
		if len(tabletCellIDs) < cellsToRemove {
			return fmt.Errorf("expected at least %d tablet cell ids for bundle %q, got %d", cellsToRemove, bundleName, len(tabletCellIDs))
		}

		for i := 0; i < cellsToRemove; i++ {
			tabletCell := tabletCellIDs[i]
			p := ypath.Path(fmt.Sprintf("#%s", tabletCell))
			if err := r.client.RemoveNode(ctx, p, &yt.RemoveNodeOptions{Force: true}); err != nil {
				return err
			}
		}
	}

	timeout := time.NewTimer(tabletCellBundleOperationTimeout)
	defer timeout.Stop()

	ticker := time.NewTicker(tabletCellBundlePollInterval)
	defer ticker.Stop()

	for {
		var tabletCellCount int64
		if err := r.client.GetNode(ctx, cypressPathToBundle.Attr("tablet_cell_count"), &tabletCellCount, nil); err != nil {
			return err
		}

		if tabletCellCount == expected {
			break
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return fmt.Errorf("timed out waiting for tablet_cell_count of %q to become %d, current value is %d", bundleName, expected, tabletCellCount)
		case <-ticker.C:
		}
	}

	return nil
}
