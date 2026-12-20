package group

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/ytsaurus"
)

func TestCreateGroupMembers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		members types.Set
		want    []string
	}{
		{name: "omitted", members: types.SetNull(types.StringType)},
		{name: "empty", members: groupMembers()},
		{name: "users and groups", members: groupMembers("alice", "developers"), want: []string{"team/alice", "team/developers"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeGroupClient{}
			res := &groupResource{client: client}
			model := groupModel(tc.members)
			model.ID = types.StringUnknown()
			model.MemberOf = groupMembers("parent")
			plan := groupPlan(t, model)
			resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
			res.Create(context.Background(), resource.CreateRequest{Plan: plan}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			want := append(slices.Clone(tc.want), "parent/team")
			checkMembershipCalls(t, client.added, want)
			got := readGroupState(t, resp.State)
			if !got.Members.Equal(tc.members) || got.ID.ValueString() != client.id.String() {
				t.Fatalf("unexpected created state: %+v", got)
			}
		})
	}
}

func TestCreateGroupMemberFailurePreservesID(t *testing.T) {
	client := &fakeGroupClient{addErr: errors.New("subject does not exist")}
	res := &groupResource{client: client}
	plan := groupPlan(t, groupModel(groupMembers("missing")))
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	res.Create(context.Background(), resource.CreateRequest{Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected an error adding the member")
	}
	if got := readGroupState(t, resp.State); got.ID.ValueString() != client.id.String() {
		t.Fatalf("created group ID was lost: %+v", got)
	}
}

func TestReadGroupMembers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prior  types.Set
		remote []string
		want   types.Set
	}{
		{name: "unmanaged", prior: types.SetNull(types.StringType), remote: []string{"alice"}, want: types.SetNull(types.StringType)},
		{name: "drift", prior: groupMembers("alice"), remote: []string{"bob", "developers"}, want: groupMembers("bob", "developers")},
		{name: "removed externally", prior: groupMembers("alice"), want: groupMembers()},
		{name: "empty stays empty", prior: groupMembers(), want: groupMembers()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeGroupClient{name: "team", members: tc.remote}
			res := &groupResource{client: client}
			state := groupState(t, groupModel(tc.prior))
			resp := resource.ReadResponse{State: state}
			res.Read(context.Background(), resource.ReadRequest{State: state}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if got := readGroupState(t, resp.State); !got.Members.Equal(tc.want) {
				t.Fatalf("members: got %s, want %s", got.Members, tc.want)
			}
		})
	}
}

func TestUpdateGroupMembers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prior   types.Set
		desired types.Set
		rename  bool
		added   []string
		removed []string
	}{
		{name: "replace", prior: groupMembers("alice", "developers"), desired: groupMembers("bob", "developers"), added: []string{"team/bob"}, removed: []string{"team/alice"}},
		{name: "clear", prior: groupMembers("alice", "developers"), desired: groupMembers(), removed: []string{"team/alice", "team/developers"}},
		{name: "unchanged", prior: groupMembers("developers", "alice"), desired: groupMembers("alice", "developers")},
		{name: "stop managing", prior: groupMembers("alice", "developers"), desired: types.SetNull(types.StringType)},
		{name: "unmanaged", prior: types.SetNull(types.StringType), desired: types.SetNull(types.StringType)},
		{name: "start managing", prior: types.SetNull(types.StringType), desired: groupMembers("bob", "developers"), added: []string{"team/bob"}, removed: []string{"team/alice"}},
		{name: "rename and replace", prior: groupMembers("alice", "developers"), desired: groupMembers("bob", "developers"), rename: true, added: []string{"renamed/bob"}, removed: []string{"renamed/alice"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeGroupClient{name: "team", members: []string{"alice", "developers"}}
			res := &groupResource{client: client}
			state := groupState(t, groupModel(tc.prior))
			model := groupModel(tc.desired)
			model.ID = types.StringUnknown()
			if tc.rename {
				model.Name = types.StringValue("renamed")
			}
			resp := resource.UpdateResponse{State: state}
			res.Update(context.Background(), resource.UpdateRequest{State: state, Plan: groupPlan(t, model)}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			checkMembershipCalls(t, client.added, tc.added)
			checkMembershipCalls(t, client.removed, tc.removed)
			got := readGroupState(t, resp.State)
			if !got.Members.Equal(tc.desired) || !got.Name.Equal(model.Name) || got.ID.ValueString() != "1-2-3-4" {
				t.Fatalf("unexpected updated state: %+v", got)
			}
			if client.name != model.Name.ValueString() {
				t.Fatalf("remote name: got %q, want %q", client.name, model.Name.ValueString())
			}
			if tc.desired.IsNull() && client.membersRead {
				t.Fatal("unmanaged members should not be read during update")
			}
		})
	}
}

func TestUpdateGroupMemberOfWithoutRename(t *testing.T) {
	client := &fakeGroupClient{name: "team"}
	res := &groupResource{client: client}
	model := groupModel(types.SetNull(types.StringType))
	model.MemberOf = groupMembers("old-parent")
	state := groupState(t, model)
	model.MemberOf = groupMembers("new-parent")
	resp := resource.UpdateResponse{State: state}
	res.Update(context.Background(), resource.UpdateRequest{State: state, Plan: groupPlan(t, model)}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	checkMembershipCalls(t, client.removed, []string{"old-parent/team"})
	checkMembershipCalls(t, client.added, []string{"new-parent/team"})
	if got := readGroupState(t, resp.State); !got.MemberOf.Equal(model.MemberOf) || !got.Name.Equal(model.Name) {
		t.Fatalf("unexpected updated state: %+v", got)
	}
}

func TestUpdateGroupMembersErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client fakeGroupClient
		want   string
	}{
		{name: "read", client: fakeGroupClient{getErr: errors.New("read failed")}, want: "Error reading group members"},
		{name: "remove", client: fakeGroupClient{removeErr: errors.New("remove failed")}, want: "Error removing member from group"},
		{name: "add", client: fakeGroupClient{addErr: errors.New("add failed")}, want: "Error adding member to group"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.client.name = "team"
			tc.client.members = []string{"alice"}
			res := &groupResource{client: &tc.client}
			state := groupState(t, groupModel(groupMembers("alice")))
			plan := groupPlan(t, groupModel(groupMembers("bob")))
			resp := resource.UpdateResponse{State: state}
			res.Update(context.Background(), resource.UpdateRequest{State: state, Plan: plan}, &resp)
			if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != tc.want {
				t.Fatalf("expected %q, got %v", tc.want, resp.Diagnostics)
			}
		})
	}
}

func TestImportGroup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		importID string
		readPath string
		wantID   string
	}{
		{name: "name", importID: "developers", readPath: "//sys/groups/developers/@id", wantID: "1-2-3-4"},
		{name: "ID-shaped name", importID: "a-b-c-d", readPath: "//sys/groups/a-b-c-d/@id", wantID: "1-2-3-4"},
		{name: "prefixed ID", importID: "#1-2-3-4", wantID: "1-2-3-4"},
		{name: "prefixed value without format validation", importID: "#opaque-id", wantID: "opaque-id"},
		{name: "name starting with ID", importID: "1-2-3-4-team", readPath: "//sys/groups/1-2-3-4-team/@id", wantID: "1-2-3-4"},
		{name: "special characters", importID: `team/ops@&*\[{`, readPath: `//sys/groups/team\/ops\@\&\*\\\[\{/@id`, wantID: "1-2-3-4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeGroupClient{importPath: tc.readPath}
			res := &groupResource{client: client}
			state := groupState(t, GroupModel{
				ID: types.StringNull(), Name: types.StringNull(),
				MemberOf: types.SetNull(types.StringType), Members: types.SetNull(types.StringType),
			})
			resp := resource.ImportStateResponse{State: state}
			res.ImportState(context.Background(), resource.ImportStateRequest{ID: tc.importID}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			got := readGroupState(t, resp.State)
			if got.ID.ValueString() != tc.wantID || !got.Members.IsNull() {
				t.Fatalf("unexpected imported state: %+v", got)
			}
			if client.importRead != (tc.readPath != "") {
				t.Fatalf("unexpected group name lookup: %v", client.importRead)
			}
		})
	}
}

func TestImportGroupUpdateMembers(t *testing.T) {
	for _, importID := range []string{"team", "#1-2-3-4"} {
		t.Run(importID, func(t *testing.T) {
			ctx := context.Background()
			client := &fakeGroupClient{
				name: "team", members: []string{"alice", "developers"},
				importPath: "//sys/groups/team/@id",
			}
			res := &groupResource{client: client}
			state := groupState(t, GroupModel{
				ID: types.StringNull(), Name: types.StringNull(),
				MemberOf: types.SetNull(types.StringType), Members: types.SetNull(types.StringType),
			})
			importResp := resource.ImportStateResponse{State: state}
			res.ImportState(ctx, resource.ImportStateRequest{ID: importID}, &importResp)
			if importResp.Diagnostics.HasError() {
				t.Fatal(importResp.Diagnostics)
			}
			readResp := resource.ReadResponse{State: importResp.State}
			res.Read(ctx, resource.ReadRequest{State: importResp.State}, &readResp)
			if readResp.Diagnostics.HasError() {
				t.Fatal(readResp.Diagnostics)
			}
			if got := readGroupState(t, readResp.State); got.Name.ValueString() != "team" || !got.Members.IsNull() {
				t.Fatalf("unexpected imported state: %+v", got)
			}

			model := groupModel(groupMembers("bob", "developers"))
			model.ID = types.StringUnknown()
			updateResp := resource.UpdateResponse{State: readResp.State}
			res.Update(ctx, resource.UpdateRequest{State: readResp.State, Plan: groupPlan(t, model)}, &updateResp)
			if updateResp.Diagnostics.HasError() {
				t.Fatal(updateResp.Diagnostics)
			}
			checkMembershipCalls(t, client.added, []string{"team/bob"})
			checkMembershipCalls(t, client.removed, []string{"team/alice"})
			if got := readGroupState(t, updateResp.State); !got.Members.Equal(model.Members) || !got.Name.Equal(model.Name) || got.ID.ValueString() != "1-2-3-4" {
				t.Fatalf("unexpected updated state: %+v", got)
			}
		})
	}
}

func TestImportGroupErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		importID string
		err      error
		want     string
	}{
		{name: "empty", want: "Import identifier must be a group name or an object ID prefixed with #."},
		{name: "missing group", importID: "missing", err: errors.New("no such group"), want: `Could not resolve group name "missing" to an object ID: no such group`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := &groupResource{client: &fakeGroupClient{getErr: tc.err}}
			model := groupModel(types.SetNull(types.StringType))
			model.ID = types.StringNull()
			resp := resource.ImportStateResponse{State: groupState(t, model)}
			res.ImportState(context.Background(), resource.ImportStateRequest{ID: tc.importID}, &resp)
			if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Detail() != tc.want {
				t.Fatalf("expected %q, got %v", tc.want, resp.Diagnostics)
			}
			if got := readGroupState(t, resp.State); !got.ID.IsNull() {
				t.Fatalf("failed import should not set ID: %+v", got)
			}
		})
	}
}

func groupMembers(names ...string) types.Set {
	values := make([]attr.Value, 0, len(names))
	for _, name := range names {
		values = append(values, types.StringValue(name))
	}
	return types.SetValueMust(types.StringType, values)
}

func groupModel(members types.Set) GroupModel {
	return GroupModel{
		ID:       types.StringValue("1-2-3-4"),
		Name:     types.StringValue("team"),
		MemberOf: types.SetNull(types.StringType),
		Members:  members,
	}
}

func groupState(t *testing.T, model GroupModel) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	var schemaResp resource.SchemaResponse
	NewGroupResource().Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	state := tfsdk.State{Schema: schemaResp.Schema}
	if diags := state.Set(ctx, model); diags.HasError() {
		t.Fatal(diags)
	}
	return state
}

func groupPlan(t *testing.T, model GroupModel) tfsdk.Plan {
	t.Helper()
	state := groupState(t, model)
	return tfsdk.Plan{Raw: state.Raw, Schema: state.Schema}
}

func readGroupState(t *testing.T, state tfsdk.State) GroupModel {
	t.Helper()
	var model GroupModel
	if diags := state.Get(context.Background(), &model); diags.HasError() {
		t.Fatal(diags)
	}
	return model
}

func checkMembershipCalls(t *testing.T, got, want []string) {
	t.Helper()
	got, want = slices.Clone(got), slices.Clone(want)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("membership calls: got %v, want %v", got, want)
	}
}

type fakeGroupClient struct {
	yt.Client
	id          yt.NodeID
	name        string
	members     []string
	added       []string
	removed     []string
	membersRead bool
	importPath  string
	importRead  bool
	getErr      error
	addErr      error
	removeErr   error
}

func (c *fakeGroupClient) CreateObject(_ context.Context, typ yt.NodeType, opts *yt.CreateObjectOptions) (yt.NodeID, error) {
	if typ != yt.NodeGroup {
		return yt.NodeID{}, fmt.Errorf("unexpected object type %q", typ)
	}
	c.id = yt.NodeID{1}
	c.name = opts.Attributes["name"].(string)
	return c.id, nil
}

func (c *fakeGroupClient) NodeExists(context.Context, ypath.YPath, *yt.NodeExistsOptions) (bool, error) {
	return true, nil
}

func (c *fakeGroupClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	if c.getErr != nil {
		return c.getErr
	}
	switch fmt.Sprint(p) {
	case c.importPath:
		c.importRead = true
		*result.(*string) = "1-2-3-4"
	case "#1-2-3-4/@":
		*result.(*ytsaurus.Group) = ytsaurus.Group{ID: "1-2-3-4", Name: c.name, Members: &c.members}
	case "#1-2-3-4/@members":
		c.membersRead = true
		*result.(*[]string) = slices.Clone(c.members)
	default:
		return fmt.Errorf("unexpected read path %q", p)
	}
	return nil
}

func (c *fakeGroupClient) SetNode(_ context.Context, p ypath.YPath, value any, _ *yt.SetNodeOptions) error {
	if !strings.HasSuffix(fmt.Sprint(p), "/@name") {
		return fmt.Errorf("unexpected write path %q", p)
	}
	// YTsaurus rejects renaming a group to its existing name.
	if value.(string) == c.name {
		return fmt.Errorf("group %q already exists", c.name)
	}
	c.name = value.(string)
	return nil
}

func (c *fakeGroupClient) AddMember(_ context.Context, group, member string, _ *yt.AddMemberOptions) error {
	c.added = append(c.added, group+"/"+member)
	return c.addErr
}

func (c *fakeGroupClient) RemoveMember(_ context.Context, group, member string, _ *yt.RemoveMemberOptions) error {
	c.removed = append(c.removed, group+"/"+member)
	return c.removeErr
}
