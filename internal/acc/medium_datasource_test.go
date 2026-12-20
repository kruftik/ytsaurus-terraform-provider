package acc

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestMediumDataSource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() + `
					data "ytsaurus_medium" "by_name" {
						name = "default"
					}

					data "ytsaurus_medium" "by_id" {
						id = data.ytsaurus_medium.by_name.id
					}
				`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.ytsaurus_medium.by_name", "name", "default"),
					resource.TestCheckResourceAttrSet("data.ytsaurus_medium.by_name", "id"),
					resource.TestCheckResourceAttr("data.ytsaurus_medium.by_id", "name", "default"),
					resource.TestCheckResourceAttrSet("data.ytsaurus_medium.by_id", "id"),
				),
			},
		},
	})
}

func TestMediumDataSourceMisconfigurations(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() + `
					data "ytsaurus_medium" "missing_lookup_key" {
					}
				`,
				ExpectError: regexp.MustCompile(`(?s)(Missing medium lookup key|one of|ExactlyOneOf)`),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + `
					data "ytsaurus_medium" "ambiguous_lookup_key" {
						id = "0-0-0-0"
						name = "default"
					}
				`,
				// The framework's ExactlyOneOf validator reports:
				// "Exactly one of these attributes must be configured: [id,name]".
				ExpectError: regexp.MustCompile(`(?s)(Ambiguous medium lookup key|Exactly one of|only one of)`),
			},
		},
	})
}
