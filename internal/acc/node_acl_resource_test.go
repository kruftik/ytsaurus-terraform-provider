package acc

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
)

func TestNodeACLResourceCreateAndUpdate(t *testing.T) {
	nodeACLResourceID := "nodeacl"
	testNodePath := "//tmp/nodeacl"

	baseACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
	}

	testACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
	}

	updatedACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionAdminister, yt.PermissionRead, yt.PermissionWrite},
			InheritanceMode: "object_and_descendants",
		},
	}

	accCreateNodeACLTestMapNode(t, testNodePath, baseACL)

	nodeACLConfig := nodeACLModelFromYT(testNodePath, testACL)
	updatedNodeACLConfig := nodeACLModelFromYT(testNodePath, updatedACL)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy:             accCheckYTsaurusACLAttribute(testNodePath, baseACL),
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceYtsaurusNodeACLConfig(nodeACLResourceID, nodeACLConfig),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusACLAttribute(testNodePath, append(baseACL, testACL...)),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceYtsaurusNodeACLConfig(nodeACLResourceID, updatedNodeACLConfig),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusACLAttribute(testNodePath, append(baseACL, updatedACL...)),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig(),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusACLAttribute(testNodePath, baseACL),
				),
			},
		},
	})
}

func nodeACLModelFromYT(nodePath string, ytACL []yt.ACE) acl.NodeACLModel {
	aclList, _ := acl.FlattenACL(ctx, ytACL)
	return acl.NodeACLModel{
		Path: types.StringValue(nodePath),
		ACL:  aclList,
	}
}

func accCreateNodeACLTestMapNode(t *testing.T, nodePath string, nodeACL []yt.ACE) {
	t.Helper()

	p := ypath.Path(nodePath)
	ok, err := testYTClient.NodeExists(ctx, p, nil)
	if err != nil {
		t.Fatalf("could not check node %q: %v", nodePath, err)
	}
	if ok {
		if err := testYTClient.RemoveNode(ctx, p, nil); err != nil {
			t.Fatalf("could not remove stale node %q: %v", nodePath, err)
		}
	}

	_, err = testYTClient.CreateNode(ctx, p, yt.NodeMap, &yt.CreateNodeOptions{
		Attributes: map[string]interface{}{
			"acl": nodeACL,
		},
	})
	if err != nil {
		t.Fatalf("could not create node %q: %v", nodePath, err)
	}

	t.Cleanup(func() {
		_ = testYTClient.RemoveNode(ctx, p, nil)
	})
}

func accResourceYtsaurusNodeACLConfig(id string, m acl.NodeACLModel, dependsOn ...string) string {
	config := fmt.Sprintf(`
		resource "ytsaurus_node_acl" %q {`, id)

	if !m.Path.IsNull() {
		config += fmt.Sprintf(`
			path = %q`, m.Path.ValueString())
	}

	ytACL, _ := acl.ExpandACL(ctx, m.ACL)
	if len(ytACL) > 0 {
		config += accAddACLConfig(ytACL)
	} else {
		config += `
			acl = []`
	}

	if len(dependsOn) > 0 {
		config += `
			depends_on = [`
		for _, dependency := range dependsOn {
			config += fmt.Sprintf(`
				%s,`, dependency)
		}
		config += `
			]`
	}

	config += `
	}`

	return config
}
