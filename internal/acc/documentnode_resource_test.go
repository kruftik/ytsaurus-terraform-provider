package acc

import (
	"fmt"
	"reflect"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestDocumentResourceCreateAndUpdate(t *testing.T) {
	resourceID := "projectdocument"
	testDocumentPath := "//home/fakedocument"
	testDocumentDefaultAccount := "default"
	testDocumentSysAccount := "sys"

	testACL := []yt.ACE{
		{
			Action:          yt.ActionAllow,
			Subjects:        []string{"users"},
			Permissions:     []string{yt.PermissionRead},
			InheritanceMode: "object_and_descendants",
		},
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy:             accCheckYTsaurusObjectDestroyed(testDocumentPath),
		Steps: []resource.TestStep{
			{
				Config:      accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, ""),
				ExpectError: regexp.MustCompile(`The argument "path" is required, but no definition was found.`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, fmt.Sprintf(`
					path = %q
				`, testDocumentPath)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusStringAttribute(testDocumentPath, "path", testDocumentPath),
					accCheckYTsaurusStringAttribute(testDocumentPath, "account", testDocumentDefaultAccount),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, fmt.Sprintf(`
					path = %q
					account = %q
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
				`, testDocumentPath, testDocumentSysAccount)+accAddACLConfig(testACL)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusStringAttribute(testDocumentPath, "path", testDocumentPath),
					accCheckYTsaurusStringAttribute(testDocumentPath, "account", testDocumentSysAccount),
					accCheckYTsaurusACLAttribute(testDocumentPath, testACL),
					accCheckYTsaurusDocumentValue(testDocumentPath, map[string]any{
						"bool_value":   true,
						"list_value":   []any{int64(1), "two", false},
						"nested_value": map[string]any{"enabled": true, "name": "nested"},
						"number_value": int64(42),
						"string_value": "hello",
					}),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, fmt.Sprintf(`
					path = %q
					account = %q
					value = {
						bool_value = false
						list_value = [3, "four", true]
						nested_value = {
							enabled = false
							name = "updated_nested"
						}
						number_value = 7
						string_value = "updated"
					}
				`, testDocumentPath, testDocumentSysAccount)+accAddACLConfig(testACL)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testDocumentPath, map[string]any{
						"bool_value":   false,
						"list_value":   []any{int64(3), "four", true},
						"nested_value": map[string]any{"enabled": false, "name": "updated_nested"},
						"number_value": int64(7),
						"string_value": "updated",
					}),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, fmt.Sprintf(`
					path = %q
					account = %q
					value = "plain string"
				`, testDocumentPath, testDocumentSysAccount)+accAddACLConfig(testACL)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testDocumentPath, "plain string"),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, fmt.Sprintf(`
					path = %q
					account = %q
					value = 42
				`, testDocumentPath, testDocumentSysAccount)+accAddACLConfig(testACL)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testDocumentPath, int64(42)),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, fmt.Sprintf(`
					path = %q
					account = %q
					value = 3.14
				`, testDocumentPath, testDocumentSysAccount)+accAddACLConfig(testACL)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testDocumentPath, 3.14),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusDocumentConfig(resourceID, fmt.Sprintf(`
					path = %q
					account = %q
					value = "2026-05-23T12:34:56.789Z"
				`, testDocumentPath, testDocumentSysAccount)+accAddACLConfig(testACL)),
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusDocumentValue(testDocumentPath, "2026-05-23T12:34:56.789Z"),
				),
			},
		},
	})
}

func accResourceYtsaurusDocumentConfig(id, body string) string {
	return fmt.Sprintf(`
		resource "ytsaurus_document" %q {
			%s
		}
	`, id, body)
}

func accCheckYTsaurusDocumentValue(objectCypressPath string, expected any) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		p := ypath.Path(objectCypressPath)
		var result any
		if err := testYTClient.GetNode(ctx, p, &result, nil); err != nil {
			return err
		}

		if !reflect.DeepEqual(normalizeDocumentElement(result), normalizeDocumentElement(expected)) {
			return fmt.Errorf("YTsaurus %q expected %v, got %v", p.String(), expected, result)
		}
		return nil
	}
}

func normalizeDocumentValue(value map[string]any) map[string]any {
	result := make(map[string]any, len(value))
	for key, element := range value {
		result[key] = normalizeDocumentElement(element)
	}
	return result
}

func normalizeDocumentElement(value any) any {
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int8:
		return int64(typed)
	case int16:
		return int64(typed)
	case int32:
		return int64(typed)
	case uint:
		return int64(typed)
	case uint8:
		return int64(typed)
	case uint16:
		return int64(typed)
	case uint32:
		return int64(typed)
	case map[string]any:
		return normalizeDocumentValue(typed)
	case []any:
		result := make([]any, 0, len(typed))
		for _, element := range typed {
			result = append(result, normalizeDocumentElement(element))
		}
		return result
	default:
		return typed
	}
}
