package acc

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"go.ytsaurus.tech/yt/go/ypath"
)

func TestUserTokenResourceCreate(t *testing.T) {
	resourceID := "testtoken"
	testUserName := "testtokenuser"
	expiresAt := "2100-01-02T03:04:05.418300Z"
	updatedExpiresAt := "2100-01-03T03:04:05.418300Z"
	tokenResourceName := fmt.Sprintf("ytsaurus_user_token.%s", resourceID)
	var tokenID string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			accCheckYTsaurusUserTokenDestroyed(&tokenID),
		),
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusUserTokenConfig(resourceID, testUserName, expiresAt),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(tokenResourceName, "user", testUserName),
					resource.TestCheckResourceAttr(tokenResourceName, "expires_at", expiresAt),
					resource.TestCheckResourceAttrSet(tokenResourceName, "created_at"),
					resource.TestCheckResourceAttrSet(tokenResourceName, "id"),
					resource.TestCheckResourceAttrSet(tokenResourceName, "token"),
					accRememberResourceID(tokenResourceName, &tokenID),
					accCheckYTsaurusUserTokenNode(tokenResourceName, testUserName, expiresAt),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusUserTokenConfig(resourceID, testUserName, updatedExpiresAt),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(tokenResourceName, "user", testUserName),
					resource.TestCheckResourceAttr(tokenResourceName, "expires_at", updatedExpiresAt),
					resource.TestCheckResourceAttrSet(tokenResourceName, "created_at"),
					resource.TestCheckResourceAttrSet(tokenResourceName, "id"),
					resource.TestCheckResourceAttrSet(tokenResourceName, "token"),
					accCheckResourceIDUnchanged(tokenResourceName, &tokenID),
					accCheckYTsaurusUserTokenNode(tokenResourceName, testUserName, updatedExpiresAt),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + accResourceYtsaurusUserTokenConfigNoExpires(resourceID, testUserName),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(tokenResourceName, "user", testUserName),
					resource.TestCheckNoResourceAttr(tokenResourceName, "expires_at"),
					resource.TestCheckResourceAttrSet(tokenResourceName, "created_at"),
					resource.TestCheckResourceAttrSet(tokenResourceName, "id"),
					resource.TestCheckResourceAttrSet(tokenResourceName, "token"),
					accCheckResourceIDUnchanged(tokenResourceName, &tokenID),
					accCheckYTsaurusUserTokenNodeWithoutExpiration(tokenResourceName, testUserName),
				),
			},
		},
	})
}

func accResourceYtsaurusUserTokenConfig(id, userName, expiresAt string) string {
	return fmt.Sprintf(`
	resource "ytsaurus_user" %q {
		name = %q
	}

	resource "ytsaurus_user_token" %q {
		user = ytsaurus_user.%s.name
		expires_at = %q
	}`, userName, userName, id, userName, expiresAt)
}

func accResourceYtsaurusUserTokenConfigNoExpires(id, userName string) string {
	return fmt.Sprintf(`
	resource "ytsaurus_user" %q {
		name = %q
	}

	resource "ytsaurus_user_token" %q {
		user = ytsaurus_user.%s.name
	}`, userName, userName, id, userName)
}

func accCheckYTsaurusUserTokenNode(resourceName, userName, expiresAt string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("resource %q not found in state", resourceName)
		}

		tokenHash := rs.Primary.ID
		p := ypath.Path(fmt.Sprintf("//sys/cypress_tokens/%s", tokenHash))
		ok, err := testYTClient.NodeExists(ctx, p, nil)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("token node %q does not exist", p.String())
		}

		var tokenUser string
		if err := testYTClient.GetNode(ctx, p.Attr("user"), &tokenUser, nil); err != nil {
			return err
		}
		if tokenUser != userName {
			return fmt.Errorf("YTsaurus %q expected user %q, got %q", p.Attr("user").String(), userName, tokenUser)
		}

		var expirationTime string
		if err := testYTClient.GetNode(ctx, p.Attr("expiration_time"), &expirationTime, nil); err != nil {
			return err
		}
		if expirationTime != expiresAt {
			return fmt.Errorf("YTsaurus %q expected expiration_time %q, got %q", p.String(), expiresAt, expirationTime)
		}

		return nil
	}
}

func accCheckYTsaurusUserTokenNodeWithoutExpiration(resourceName, userName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("resource %q not found in state", resourceName)
		}

		tokenHash := rs.Primary.ID
		p := ypath.Path(fmt.Sprintf("//sys/cypress_tokens/%s", tokenHash))
		ok, err := testYTClient.NodeExists(ctx, p, nil)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("token node %q does not exist", p.String())
		}

		var tokenUser string
		if err := testYTClient.GetNode(ctx, p.Attr("user"), &tokenUser, nil); err != nil {
			return err
		}
		if tokenUser != userName {
			return fmt.Errorf("YTsaurus %q expected user %q, got %q", p.Attr("user").String(), userName, tokenUser)
		}

		ok, err = testYTClient.NodeExists(ctx, p.Attr("expiration_time"), nil)
		if err != nil {
			return err
		}
		if ok {
			return fmt.Errorf("YTsaurus %q unexpectedly exists", p.Attr("expiration_time").String())
		}

		return nil
	}
}

func accCheckYTsaurusUserTokenDestroyed(tokenID *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if *tokenID == "" {
			return fmt.Errorf("token ID was not recorded")
		}

		p := ypath.Path(fmt.Sprintf("//sys/cypress_tokens/%s", *tokenID))
		ok, err := testYTClient.NodeExists(ctx, p, nil)
		if err != nil {
			return err
		}
		if ok {
			return fmt.Errorf("token node %q unexpectedly exists", p.String())
		}

		return nil
	}
}

func accRememberResourceID(resourceName string, resourceID *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("resource %q not found in state", resourceName)
		}
		*resourceID = rs.Primary.ID
		return nil
	}
}

func accCheckResourceIDUnchanged(resourceName string, resourceID *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if *resourceID == "" {
			return fmt.Errorf("resource %q previous ID was not recorded", resourceName)
		}

		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("resource %q not found in state", resourceName)
		}
		if rs.Primary.ID != *resourceID {
			return fmt.Errorf("resource %q expected ID to remain %q, got %q", resourceName, *resourceID, rs.Primary.ID)
		}

		return nil
	}
}
