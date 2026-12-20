package acc

import (
	"context"
	"regexp"
	"terraform-provider-ytsaurus/internal/resource/acl"
	"terraform-provider-ytsaurus/internal/resource/mapnode"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestACLSchemaMisconfigurations(t *testing.T) {
	ctx := context.Background()
	resourceID := "acltest"
	testMapNodePath := "/tmp/acltest"
	testMapNodeTmpAccount := "tmp"
	inheritAcl := true

	badActionACL := []yt.ACE{
		{
			Action:          "fake",
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
	}
	badPermissionsACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{"fake"},
			InheritanceMode: "object_and_descendants",
		},
	}
	badActionACLModel, _ := acl.FlattenACL(ctx, badActionACL)
	badPermissionsACLModel, _ := acl.FlattenACL(ctx, badPermissionsACL)

	vitalTrue := true
	missingVitalACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRegisterQueueConsumer},
			InheritanceMode: "object_and_descendants",
		},
	}
	mixedRegisterQueueConsumerACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRegisterQueueConsumer, yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
			Vital:           &vitalTrue,
		},
	}
	unexpectedVitalACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
			Vital:           &vitalTrue,
		},
	}
	missingVitalACLModel, _ := acl.FlattenACL(ctx, missingVitalACL)
	mixedRegisterQueueConsumerACLModel, _ := acl.FlattenACL(ctx, mixedRegisterQueueConsumerACL)
	unexpectedVitalACLModel, _ := acl.FlattenACL(ctx, unexpectedVitalACL)

	mapNodeConfigBadActionACL := mapnode.MapNodeModel{
		Path:       types.StringValue(testMapNodePath),
		Account:    types.StringValue(testMapNodeTmpAccount),
		InheritACL: types.BoolValue(inheritAcl),
		ACL:        badActionACLModel,
	}

	mapNodeConfigBadPermissionsACL := mapnode.MapNodeModel{
		Path:       types.StringValue(testMapNodePath),
		Account:    types.StringValue(testMapNodeTmpAccount),
		InheritACL: types.BoolValue(inheritAcl),
		ACL:        badPermissionsACLModel,
	}

	mapNodeConfigMissingVitalACL := mapnode.MapNodeModel{
		Path:       types.StringValue(testMapNodePath),
		Account:    types.StringValue(testMapNodeTmpAccount),
		InheritACL: types.BoolValue(inheritAcl),
		ACL:        missingVitalACLModel,
	}

	mapNodeConfigMixedRegisterQueueConsumerACL := mapnode.MapNodeModel{
		Path:       types.StringValue(testMapNodePath),
		Account:    types.StringValue(testMapNodeTmpAccount),
		InheritACL: types.BoolValue(inheritAcl),
		ACL:        mixedRegisterQueueConsumerACLModel,
	}

	mapNodeConfigUnexpectedVitalACL := mapnode.MapNodeModel{
		Path:       types.StringValue(testMapNodePath),
		Account:    types.StringValue(testMapNodeTmpAccount),
		InheritACL: types.BoolValue(inheritAcl),
		ACL:        unexpectedVitalACLModel,
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceYtsaurusMapNodeConfig(resourceID, mapNodeConfigBadActionACL),
				ExpectError: regexp.MustCompile(`action value must be one of: \["\\"allow\\"" "\\"deny\\""\]`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceYtsaurusMapNodeConfig(resourceID, mapNodeConfigBadPermissionsACL),
				ExpectError: regexp.MustCompile(`permissions\[Value\("fake"\)\] value must be one of:`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceYtsaurusMapNodeConfig(resourceID, mapNodeConfigMissingVitalACL),
				ExpectError: regexp.MustCompile(`Attribute "vital" must be specified`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceYtsaurusMapNodeConfig(resourceID, mapNodeConfigMixedRegisterQueueConsumerACL),
				ExpectError: regexp.MustCompile(`Permission "register_queue_consumer" cannot be combined`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceYtsaurusMapNodeConfig(resourceID, mapNodeConfigUnexpectedVitalACL),
				ExpectError: regexp.MustCompile(`Attribute "vital" can only be specified`),
			},
		},
	})

}
