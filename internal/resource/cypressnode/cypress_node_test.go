package cypressnode

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
)

func emptyACLList(t *testing.T) types.List {
	t.Helper()
	nullList, diags := acl.FlattenACL(context.Background(), nil)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	empty, diags := types.ListValue(nullList.ElementType(context.Background()), []attr.Value{})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	return empty
}

func nullACLList(t *testing.T) types.List {
	t.Helper()
	nullList, diags := acl.FlattenACL(context.Background(), nil)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	return nullList
}

func TestUpdateSkipsUnmanagedACL(t *testing.T) {
	ctx := context.Background()
	client := &fakeCypressNodeClient{}

	state := Model{
		ID:   types.StringValue("node-id"),
		Path: types.StringValue("//home/node"),
		ACL:  nullACLList(t),
	}
	plan := Model{
		Path:    types.StringValue("//home/node"),
		Account: types.StringValue("account"),
		ACL:     nullACLList(t),
	}

	diags := Update(ctx, client, "node", state, plan, nil)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if client.setPathContains("/@acl") {
		t.Fatalf("expected unmanaged ACL to be skipped, got set calls %#v", client.sets)
	}
}

func TestUpdateSkipsUnchangedACL(t *testing.T) {
	ctx := context.Background()
	client := &fakeCypressNodeClient{}

	managedACL, diags := acl.FlattenACL(ctx, []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: acl.InheritanceModeObjectAndDescendants,
		},
	})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	state := Model{
		ID:      types.StringValue("node-id"),
		Path:    types.StringValue("//home/node"),
		Account: types.StringValue("old"),
		ACL:     managedACL,
	}
	plan := Model{
		Path:    types.StringValue("//home/node"),
		Account: types.StringValue("new"),
		ACL:     managedACL,
	}

	diags = Update(ctx, client, "node", state, plan, nil)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if client.setPathContains("/@acl") {
		t.Fatalf("expected unchanged ACL to be skipped, got set calls %#v", client.sets)
	}
}

func TestUpdateSetsExplicitEmptyACL(t *testing.T) {
	ctx := context.Background()
	client := &fakeCypressNodeClient{}

	state := Model{
		ID:   types.StringValue("node-id"),
		Path: types.StringValue("//home/node"),
		ACL:  nullACLList(t),
	}
	plan := Model{
		Path:    types.StringValue("//home/node"),
		Account: types.StringValue("account"),
		ACL:     emptyACLList(t),
	}

	diags := Update(ctx, client, "node", state, plan, nil)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	aclSet, ok := client.setValue("/@acl")
	if !ok {
		t.Fatalf("expected explicit empty ACL to be set, got set calls %#v", client.sets)
	}
	ytACL, ok := aclSet.([]yt.ACE)
	if !ok {
		t.Fatalf("expected ACL value []yt.ACE, got %T", aclSet)
	}
	if ytACL == nil || len(ytACL) != 0 {
		t.Fatalf("expected non-nil empty ACL, got %#v", ytACL)
	}
}

func TestReadPreservesUnmanagedACL(t *testing.T) {
	ctx := context.Background()
	remoteACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: acl.InheritanceModeObjectAndDescendants,
		},
	}
	client := &fakeCypressNodeClient{
		values: map[string]any{
			"#node-id/@path":    "//home/node",
			"#node-id/@account": "tmp",
			"#node-id/@acl":     remoteACL,
		},
	}
	prior := Model{
		ID:   types.StringValue("node-id"),
		Path: types.StringValue("//home/node"),
		ACL:  nullACLList(t),
	}

	got, exists, diags := Read(ctx, client, "node", prior)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !exists {
		t.Fatal("expected node to exist")
	}
	if !got.ACL.IsNull() {
		t.Fatalf("expected unmanaged ACL to stay null, got %#v", got.ACL)
	}
}

func TestReadUsesRemoteACLWhenManaged(t *testing.T) {
	ctx := context.Background()
	remoteACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionRead, yt.PermissionWrite},
			InheritanceMode: acl.InheritanceModeObjectAndDescendants,
		},
	}
	client := &fakeCypressNodeClient{
		values: map[string]any{
			"#node-id/@path":    "//home/node",
			"#node-id/@account": "tmp",
			"#node-id/@acl":     remoteACL,
		},
	}
	prior := Model{
		ID:   types.StringValue("node-id"),
		Path: types.StringValue("//home/node"),
		ACL:  emptyACLList(t),
	}

	got, exists, diags := Read(ctx, client, "node", prior)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !exists {
		t.Fatal("expected node to exist")
	}
	if got.ACL.IsNull() || len(got.ACL.Elements()) != 1 {
		t.Fatalf("expected remote ACL in state, got %#v", got.ACL)
	}
}

func TestReadPreservesExplicitEmptyACL(t *testing.T) {
	ctx := context.Background()
	client := &fakeCypressNodeClient{
		values: map[string]any{
			"#node-id/@path":    "//home/node",
			"#node-id/@account": "tmp",
			"#node-id/@acl":     []yt.ACE{},
		},
	}
	prior := Model{
		ID:   types.StringValue("node-id"),
		Path: types.StringValue("//home/node"),
		ACL:  emptyACLList(t),
	}

	got, exists, diags := Read(ctx, client, "node", prior)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !exists {
		t.Fatal("expected node to exist")
	}
	if got.ACL.IsNull() || len(got.ACL.Elements()) != 0 {
		t.Fatalf("expected non-null empty ACL in state, got %#v", got.ACL)
	}
}

func TestDeleteRemovesNodeByID(t *testing.T) {
	ctx := context.Background()
	client := &fakeCypressNodeClient{}

	diags := Delete(ctx, client, "node", "1-2-3-4")
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if len(client.removed) != 1 || client.removed[0] != "#1-2-3-4" {
		t.Fatalf("expected removal by object ID, got %#v", client.removed)
	}
}

func TestCreateCleansUpCreatedNodeWhenAccountReadFails(t *testing.T) {
	ctx := context.Background()
	client := &fakeCypressNodeClient{
		createdID: yt.NodeID{1, 2, 3, 4},
		getErr:    errors.New("read account failed"),
	}

	plan := Model{
		Path: types.StringValue("//home/node"),
		ACL:  nullACLList(t),
	}

	_, diags := Create(ctx, client, "node", yt.NodeMap, plan, nil)
	if !diags.HasError() {
		t.Fatal("expected diagnostics from failed account read")
	}

	if len(client.removed) != 1 || client.removed[0] != "#0-0-0-4030201" {
		t.Fatalf("expected cleanup removal by created ID, got %#v", client.removed)
	}
}

type fakeCypressNodeClient struct {
	sets      []fakeCypressSet
	removed   []string
	createdID yt.NodeID
	getErr    error
	values    map[string]any
}

type fakeCypressSet struct {
	path  string
	value any
}

func (c *fakeCypressNodeClient) NodeExists(context.Context, ypath.YPath, *yt.NodeExistsOptions) (bool, error) {
	return true, nil
}

func (c *fakeCypressNodeClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	if c.getErr != nil {
		return c.getErr
	}
	if c.values == nil {
		return nil
	}
	value, ok := c.values[fmt.Sprint(p)]
	if !ok {
		return fmt.Errorf("missing value for %q", fmt.Sprint(p))
	}
	switch target := result.(type) {
	case *string:
		*target = value.(string)
	case *[]yt.ACE:
		*target = value.([]yt.ACE)
	default:
		return fmt.Errorf("unexpected result type %T", result)
	}
	return nil
}

func (c *fakeCypressNodeClient) SetNode(_ context.Context, p ypath.YPath, value any, _ *yt.SetNodeOptions) error {
	c.sets = append(c.sets, fakeCypressSet{path: fmt.Sprint(p), value: value})
	return nil
}

func (c *fakeCypressNodeClient) RemoveNode(_ context.Context, p ypath.YPath, _ *yt.RemoveNodeOptions) error {
	c.removed = append(c.removed, fmt.Sprint(p))
	return nil
}

func (c *fakeCypressNodeClient) CreateNode(context.Context, ypath.YPath, yt.NodeType, *yt.CreateNodeOptions) (yt.NodeID, error) {
	return c.createdID, nil
}

func (c *fakeCypressNodeClient) setPathContains(fragment string) bool {
	_, ok := c.setValue(fragment)
	return ok
}

func (c *fakeCypressNodeClient) setValue(pathFragment string) (any, bool) {
	for _, set := range c.sets {
		if strings.Contains(set.path, pathFragment) {
			return set.value, true
		}
	}
	return nil, false
}
