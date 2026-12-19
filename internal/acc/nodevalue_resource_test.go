package acc

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestNodeValueResourceCreateAndUpdate(t *testing.T) {
	resourceID := "nodevalue"
	testNodePath := "//home/fakenodevalue"
	testDocumentKeyPath := "//home/fakenodevalue_document_key"
	testAttributeNodePath := "//home/fakenodevalue_attribute"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			accCheckYTsaurusObjectDestroyed(testNodePath),
			accCheckYTsaurusObjectDestroyed(testDocumentKeyPath),
			accCheckYTsaurusObjectDestroyed(testAttributeNodePath),
		),
		Steps: []resource.TestStep{
			{
				Config:      accGetYTLocalDockerProviderConfig() + accResourceYtsaurusNodeValueConfig(resourceID, ""),
				ExpectError: regexp.MustCompile(`The argument "path" is required, but no definition was found.`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusNodeValueConfig(resourceID, fmt.Sprintf(`
					path = %q
					value = "missing"
				`, "//home/missingnodevalue")),
				ExpectError: regexp.MustCompile(`The node "//home/missingnodevalue" does not exist.`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusNodeValueConfig(resourceID, fmt.Sprintf(`
					path = %q
					recursive = true
					value = "missing parent"
				`, "//home/missingnodevalue_parent/value")),
				ExpectError: regexp.MustCompile(`The parent node "//home/missingnodevalue_parent" does not exist.`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig("existingdocument", fmt.Sprintf(`
					path = %q
				`, testNodePath)) + accResourceYtsaurusNodeValueConfig(resourceID, fmt.Sprintf(`
					path = ytsaurus_document.existingdocument.path
					value = {
						bool_value = true
						list_value = [1, "two", false]
						nested_value = {
							enabled = true
							name = "nested"
						}
						number_value = 42
						string_value = "hello"
					}
				`)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testNodePath, map[string]any{
						"bool_value":   true,
						"list_value":   []any{int64(1), "two", false},
						"nested_value": map[string]any{"enabled": true, "name": "nested"},
						"number_value": int64(42),
						"string_value": "hello",
					}),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig("existingdocument", fmt.Sprintf(`
					path = %q
				`, testNodePath)) + accResourceYtsaurusNodeValueConfig(resourceID, `
					path = ytsaurus_document.existingdocument.path
					value = "plain string"
				`),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testNodePath, "plain string"),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig("existingdocument", fmt.Sprintf(`
					path = %q
				`, testNodePath)) + accResourceYtsaurusNodeValueConfig(resourceID, `
					path = ytsaurus_document.existingdocument.path
					value = 42
				`),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testNodePath, int64(42)),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig("existingdocument", fmt.Sprintf(`
					path = %q
				`, testNodePath)) + accResourceYtsaurusNodeValueConfig(resourceID, `
					path = ytsaurus_document.existingdocument.path
					recursive = true
					value = 3.14
				`),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testNodePath, 3.14),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig("keydocument", fmt.Sprintf(`
					path = %q
					value = {
						existing = "base"
					}
				`, testDocumentKeyPath)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testDocumentKeyPath, map[string]any{
						"existing": "base",
					}),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig("keydocument", fmt.Sprintf(`
					path = %q
				`, testDocumentKeyPath)) + accResourceYtsaurusNodeValueConfig("documentkey", `
					path = "${ytsaurus_document.keydocument.path}/managed_key"
					recursive = true
					value = {
						enabled = true
					}
				`),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testDocumentKeyPath, map[string]any{
						"existing":    "base",
						"managed_key": map[string]any{"enabled": true},
					}),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + fmt.Sprintf(`
					resource "ytsaurus_map_node" "attributenode" {
						path = %q
					}

					resource "ytsaurus_node_value" "attributelist" {
						path = "${ytsaurus_map_node.attributenode.path}/@custom_list"
						recursive = true
						value = tolist(["read", "write"])
					}
				`, testAttributeNodePath),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusListAttribute(testAttributeNodePath, "custom_list", []string{"read", "write"}),
				),
			},
		},
	})
}

func accResourceYtsaurusNodeValueConfig(id, body string) string {
	return fmt.Sprintf(`
		resource "ytsaurus_node_value" %q {
			%s
		}
	`, id, body)
}
