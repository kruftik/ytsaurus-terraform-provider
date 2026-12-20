package acc

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestAccessControlObjectNamespaceAndObjectCreateAndUpdate(t *testing.T) {
	nsName := "tf_test_aco_ns"
	acoName := "tf_test_aco_obj"
	nsPath := fmt.Sprintf("//sys/access_control_object_namespaces/%s", nsName)
	acoPath := fmt.Sprintf("%s/%s", nsPath, acoName)

	initialNSACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionAdminister},
			InheritanceMode: "object_and_descendants",
		},
	}
	updatedNSACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionAdminister, yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
	}
	initialPrincipalACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionUse, yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
	}
	updatedPrincipalACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionUse, yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionAdminister},
			InheritanceMode: "object_and_descendants",
		},
	}
	acoACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"admins"},
			Permissions:     []string{yt.PermissionAdminister, yt.PermissionRemove},
			InheritanceMode: "object_and_descendants",
		},
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			accCheckYTsaurusObjectDestroyed(acoPath),
			accCheckYTsaurusObjectDestroyed(nsPath),
		),
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceACONamespaceConfig("ns", nsName, initialNSACL, true) +
					accResourceACOConfig("obj", "ytsaurus_access_control_object_namespace.ns.name", acoName, initialPrincipalACL, nil, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusStringAttribute(nsPath, "name", nsName),
					accCheckYTsaurusBoolAttribute(nsPath, "inherit_acl", true),
					accCheckYTsaurusACLAttribute(nsPath, initialNSACL),
					accCheckYTsaurusStringAttribute(acoPath, "name", acoName),
					accCheckYTsaurusStringAttribute(acoPath, "namespace", nsName),
					accCheckYTsaurusBoolAttribute(acoPath, "inherit_acl", true),
					accCheckYTsaurusNamedACLAttribute(acoPath, "principal_acl", initialPrincipalACL),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() +
					accResourceACONamespaceConfig("ns", nsName, updatedNSACL, false) +
					accResourceACOConfig("obj", "ytsaurus_access_control_object_namespace.ns.name", acoName, updatedPrincipalACL, acoACL, false) +
					`
					data "ytsaurus_access_control_object_namespace" "by_name" {
						name = ytsaurus_access_control_object_namespace.ns.name
					}
					data "ytsaurus_access_control_object_namespace" "by_id" {
						id = ytsaurus_access_control_object_namespace.ns.id
					}
					data "ytsaurus_access_control_object" "by_name" {
						namespace = ytsaurus_access_control_object.obj.namespace
						name      = ytsaurus_access_control_object.obj.name
					}
					data "ytsaurus_access_control_object" "by_id" {
						id = ytsaurus_access_control_object.obj.id
					}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusBoolAttribute(nsPath, "inherit_acl", false),
					accCheckYTsaurusACLAttribute(nsPath, updatedNSACL),
					accCheckYTsaurusBoolAttribute(acoPath, "inherit_acl", false),
					accCheckYTsaurusACLAttribute(acoPath, acoACL),
					accCheckYTsaurusNamedACLAttribute(acoPath, "principal_acl", updatedPrincipalACL),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object_namespace.by_name", "name", nsName),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object_namespace.by_name", "inherit_acl", "false"),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object_namespace.by_id", "name", nsName),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object.by_name", "namespace", nsName),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object.by_name", "name", acoName),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object.by_name", "inherit_acl", "false"),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object.by_name", "principal_acl.#", "2"),
					resource.TestCheckResourceAttr("data.ytsaurus_access_control_object.by_id", "name", acoName),
				),
			},
		},
	})
}

func accCheckYTsaurusNamedACLAttribute(objectCypressPath, attrName string, value []yt.ACE) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		p := ypath.Path(objectCypressPath).Attr(attrName)
		var result []yt.ACE
		if err := testYTClient.GetNode(ctx, p, &result, nil); err != nil {
			return err
		}

		if len(result) == 0 && len(value) == 0 {
			return nil
		}
		if len(result) != len(value) {
			return fmt.Errorf("YTsaurus %q expected %v, got %v", p.String(), value, result)
		}

		for i := range result {
			sort.Strings(result[i].Subjects)
			sort.Strings(value[i].Subjects)
			sort.Strings(result[i].Permissions)
			sort.Strings(value[i].Permissions)
		}

		if !reflect.DeepEqual(result, value) {
			return fmt.Errorf("YTsaurus %q expected %v, got %v", p.String(), value, result)
		}
		return nil
	}
}

func accResourceACONamespaceConfig(id, name string, aclEntries []yt.ACE, inheritACL bool) string {
	config := fmt.Sprintf(`
	resource "ytsaurus_access_control_object_namespace" %q {
		name = %q
		inherit_acl = %t`, id, name, inheritACL)
	if aclEntries != nil {
		config += accAddACLConfig(aclEntries)
	}
	config += `
	}`
	return config
}

func accResourceACOConfig(id, namespaceExpr, name string, principalACL, aclEntries []yt.ACE, inheritACL bool) string {
	config := fmt.Sprintf(`
	resource "ytsaurus_access_control_object" %q {
		namespace = %s
		name = %q
		inherit_acl = %t`, id, namespaceExpr, name, inheritACL)
	if principalACL != nil {
		config += strings.Replace(accAddACLConfig(principalACL), "acl = [", "principal_acl = [", 1)
	}
	if aclEntries != nil {
		config += accAddACLConfig(aclEntries)
	}
	config += `
	}`
	return config
}
