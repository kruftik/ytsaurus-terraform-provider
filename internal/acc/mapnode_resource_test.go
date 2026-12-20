package acc

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"go.ytsaurus.tech/yt/go/yt"

	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/resource/mapnode"
)

func TestMapNodeResourceCreateAndUpdate(t *testing.T) {
	ctx := context.Background()
	resourceID := "projecthome"
	testMapNodePath := "//home/fakeproject"
	testMapNodeDefaultAccount := "default"
	testMapNodeSysAccount := "sys"
	inheritAclTrue := true
	inheritAclFalse := false

	testACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionAdminister, yt.PermissionRead, yt.PermissionWrite, yt.PermissionRemove},
			InheritanceMode: "object_and_descendants",
		},
	}
	testACLModel, _ := acl.FlattenACL(ctx, testACL)

	configEmpty := mapnode.MapNodeModel{}

	configCreateWithoutOptions := mapnode.MapNodeModel{
		Path: types.StringValue(testMapNodePath),
	}

	configCreateUpdate := mapnode.MapNodeModel{
		Path:       types.StringValue(testMapNodePath),
		InheritACL: types.BoolValue(inheritAclFalse),
		Account:    types.StringValue(testMapNodeSysAccount),
		ACL:        testACLModel,
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy:             accCheckYTsaurusObjectDestroyed(testMapNodePath),
		Steps: []resource.TestStep{
			{
				Config:      accGetYTLocalDockerProviderConfig() + accResourceYtsaurusMapNodeConfig(resourceID, configEmpty),
				ExpectError: regexp.MustCompile(`The argument "path" is required, but no definition was found.`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusMapNodeConfig(resourceID, configCreateWithoutOptions),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusStringAttribute(testMapNodePath, "path", testMapNodePath),
					accCheckYTsaurusStringAttribute(testMapNodePath, "account", testMapNodeDefaultAccount),
					accCheckYTsaurusBoolAttribute(testMapNodePath, "inherit_acl", inheritAclTrue),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusMapNodeConfig(resourceID, configCreateUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusStringAttribute(testMapNodePath, "path", testMapNodePath),
					accCheckYTsaurusStringAttribute(testMapNodePath, "account", testMapNodeSysAccount),
					accCheckYTsaurusBoolAttribute(testMapNodePath, "inherit_acl", inheritAclFalse),
					accCheckYTsaurusACLAttribute(testMapNodePath, testACL),
				),
			},
		},
	})
}

func TestMapNodeResourceCreateWithAllOptions(t *testing.T) {
	ctx := context.Background()
	resourceID := "projecthome"
	testMapNodePath := "//home/fakeproject"
	testMapNodeSysAccount := "sys"
	inheritAclFalse := false

	testACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionAdminister, yt.PermissionRead, yt.PermissionWrite, yt.PermissionRemove},
			InheritanceMode: "object_and_descendants",
		},
	}
	testACLModel, _ := acl.FlattenACL(ctx, testACL)

	configCreate := mapnode.MapNodeModel{
		Path:       types.StringValue(testMapNodePath),
		InheritACL: types.BoolValue(inheritAclFalse),
		Account:    types.StringValue(testMapNodeSysAccount),
		ACL:        testACLModel,
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy:             accCheckYTsaurusObjectDestroyed(testMapNodePath),
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusMapNodeConfig(resourceID, configCreate),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusStringAttribute(testMapNodePath, "path", testMapNodePath),
					accCheckYTsaurusStringAttribute(testMapNodePath, "account", testMapNodeSysAccount),
					accCheckYTsaurusBoolAttribute(testMapNodePath, "inherit_acl", inheritAclFalse),
					accCheckYTsaurusACLAttribute(testMapNodePath, testACL),
				),
			},
		},
	})
}

func TestMapNodeResourceRegisterQueueConsumerACL(t *testing.T) {
	ctx := context.Background()
	resourceID := "queuehome"
	testMapNodePath := "//home/fakequeueproject"
	vitalTrue := true
	vitalFalse := false

	initialACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionRegisterQueueConsumer},
			InheritanceMode: "object_and_descendants",
			Vital:           &vitalFalse,
		},
	}

	updatedACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionRegisterQueueConsumer},
			InheritanceMode: "object_and_descendants",
			Vital:           &vitalTrue,
		},
	}

	initialACLModel, _ := acl.FlattenACL(ctx, initialACL)
	updatedACLModel, _ := acl.FlattenACL(ctx, updatedACL)

	configInitial := mapnode.MapNodeModel{
		Path: types.StringValue(testMapNodePath),
		ACL:  initialACLModel,
	}
	configUpdated := mapnode.MapNodeModel{
		Path: types.StringValue(testMapNodePath),
		ACL:  updatedACLModel,
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy:             accCheckYTsaurusObjectDestroyed(testMapNodePath),
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusMapNodeConfig(resourceID, configInitial),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusACLAttribute(testMapNodePath, initialACL),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusMapNodeConfig(resourceID, configUpdated),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusACLAttribute(testMapNodePath, updatedACL),
				),
			},
		},
	})
}

// func accResourceYtsaurusMapNodeConfig(resource, id, path, account string, inheritAcl bool, acl []yt.ACE) string {
func accResourceYtsaurusMapNodeConfig(id string, m mapnode.MapNodeModel) string {
	ctx := context.Background()
	config := fmt.Sprintf(`
		resource "ytsaurus_map_node" %q {`, id)

	if !m.Path.IsNull() {
		config += fmt.Sprintf(`
			path = %q`, m.Path.ValueString())
	}

	if !m.Account.IsNull() {
		config += fmt.Sprintf(`
		account = %q`, m.Account.ValueString())
	}

	if !m.InheritACL.IsNull() {
		config += fmt.Sprintf(`
		inherit_acl = %t`, m.InheritACL.ValueBool())
	}

	ytACL, _ := acl.ExpandACL(ctx, m.ACL)
	if len(ytACL) > 0 {
		config += accAddACLConfig(ytACL)
	}

	config += `
	}`

	return config
}
