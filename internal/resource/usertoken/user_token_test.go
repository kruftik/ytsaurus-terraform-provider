package usertoken

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestTokenSHA256(t *testing.T) {
	got := tokenSHA256("token")
	want := "3c469e9d6c5875d37a43f353d4f88e61fcf812c66eee3457465a40b0da4153e0"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestTokenExpirationTime(t *testing.T) {
	expiresAt := "2100-01-02T03:04:05.418300Z"
	expirationTime, err := tokenExpirationTime(types.StringValue(expiresAt))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if expirationTime != expiresAt {
		t.Fatalf("expected %q, got %q", expiresAt, expirationTime)
	}
}

func TestTokenExpirationTimeRejectsNonCanonicalValue(t *testing.T) {
	now := time.Date(2026, 5, 19, 12, 28, 49, 418300000, time.UTC)

	tests := []string{
		"2100-01-02T03:04:05.418300123Z",
		"2100-01-02T06:04:05.418300+03:00",
		"2100-01-02T03:04:05Z",
	}

	for _, expiresAt := range tests {
		t.Run(expiresAt, func(t *testing.T) {
			_, err := tokenExpirationTimeAt(types.StringValue(expiresAt), now)
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestTokenExpirationTimeAllowsCurrentValue(t *testing.T) {
	now := time.Date(2026, 5, 19, 12, 28, 49, 418300000, time.UTC)
	expiresAt := "2026-05-19T12:28:49.418300Z"
	expirationTime, err := tokenExpirationTimeAt(types.StringValue(expiresAt), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if expirationTime != expiresAt {
		t.Fatalf("expected %q, got %q", expiresAt, expirationTime)
	}
}

func TestTokenExpirationTimeRejectsInvalidValue(t *testing.T) {
	_, err := tokenExpirationTime(types.StringValue("not-a-time"))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestTokenExpirationTimeRejectsPastValue(t *testing.T) {
	expiresAt := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	_, err := tokenExpirationTime(types.StringValue(expiresAt))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestReadTokenExpiresAt(t *testing.T) {
	ctx := context.Background()
	tokenHash := "hash"
	expiresAt := "2100-01-02T03:04:05.418300Z"
	client := &fakeUserTokenClient{
		exists: map[string]bool{
			tokenNodePath(tokenHash).Attr("expiration_time").String(): true,
		},
		values: map[string]string{
			tokenNodePath(tokenHash).Attr("expiration_time").String(): expiresAt,
		},
	}

	resource := &userTokenResource{client: client}
	got, err := resource.readTokenExpiresAt(ctx, tokenHash)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got.ValueString() != expiresAt {
		t.Fatalf("expected %q, got %q", expiresAt, got.ValueString())
	}
}

func TestReadTokenExpiresAtReturnsNullWhenAttributeMissing(t *testing.T) {
	resource := &userTokenResource{client: &fakeUserTokenClient{exists: map[string]bool{}, values: map[string]string{}}}

	got, err := resource.readTokenExpiresAt(context.Background(), "hash")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !got.IsNull() {
		t.Fatalf("expected null expires_at, got %q", got.ValueString())
	}
}

func TestCreateRevokesIssuedTokenWhenExpirationWriteFails(t *testing.T) {
	ctx := context.Background()
	issuedToken := "issued-token"
	client := &fakeUserTokenClient{
		exists:      map[string]bool{},
		values:      map[string]string{},
		issuedToken: issuedToken,
		setErr:      errors.New("set failed"),
	}
	res := &userTokenResource{client: client}

	req := userTokenCreateRequest(t, ctx, "alice", types.StringValue("2100-01-02T03:04:05.418300Z"))
	resp := &resource.CreateResponse{}
	res.Create(ctx, req, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected create diagnostics")
	}
	if len(client.revoked) != 1 || client.revoked[0] != issuedToken {
		t.Fatalf("expected issued token to be revoked, got %#v", client.revoked)
	}
}

func TestCreateRevokesIssuedTokenWhenCreationTimeReadFails(t *testing.T) {
	ctx := context.Background()
	issuedToken := "issued-token"
	client := &fakeUserTokenClient{
		exists:      map[string]bool{},
		values:      map[string]string{},
		issuedToken: issuedToken,
	}
	res := &userTokenResource{client: client}

	req := userTokenCreateRequest(t, ctx, "alice", types.StringNull())
	resp := &resource.CreateResponse{}
	res.Create(ctx, req, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected create diagnostics")
	}
	if len(client.revoked) != 1 || client.revoked[0] != issuedToken {
		t.Fatalf("expected issued token to be revoked, got %#v", client.revoked)
	}
}

func userTokenCreateRequest(t *testing.T, ctx context.Context, user string, expiresAt types.String) resource.CreateRequest {
	t.Helper()

	var schemaResponse resource.SchemaResponse
	NewUserTokenResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)

	raw := map[string]tftypes.Value{
		"id":         terraformStringValue(t, ctx, types.StringUnknown()),
		"user":       terraformStringValue(t, ctx, types.StringValue(user)),
		"expires_at": terraformStringValue(t, ctx, expiresAt),
		"created_at": terraformStringValue(t, ctx, types.StringUnknown()),
		"token":      terraformStringValue(t, ctx, types.StringUnknown()),
	}

	return resource.CreateRequest{
		Plan: tfsdk.Plan{
			Schema: schemaResponse.Schema,
			Raw:    tftypes.NewValue(schemaResponse.Schema.Type().TerraformType(ctx), raw),
		},
	}
}

func terraformStringValue(t *testing.T, ctx context.Context, value types.String) tftypes.Value {
	t.Helper()

	terraformValue, err := value.ToTerraformValue(ctx)
	if err != nil {
		t.Fatalf("convert Terraform string: %v", err)
	}
	return terraformValue
}

type fakeUserTokenClient struct {
	exists      map[string]bool
	values      map[string]string
	issuedToken string
	setErr      error
	revoked     []string
}

func (c *fakeUserTokenClient) NodeExists(_ context.Context, p ypath.YPath, _ *yt.NodeExistsOptions) (bool, error) {
	return c.exists[fmt.Sprint(p)], nil
}

func (c *fakeUserTokenClient) GetNode(_ context.Context, p ypath.YPath, result any, _ *yt.GetNodeOptions) error {
	value, ok := c.values[fmt.Sprint(p)]
	if !ok {
		return fmt.Errorf("missing value for %q", fmt.Sprint(p))
	}
	target, ok := result.(*string)
	if !ok {
		return fmt.Errorf("expected *string result, got %T", result)
	}
	*target = value
	return nil
}

func (c *fakeUserTokenClient) SetNode(context.Context, ypath.YPath, any, *yt.SetNodeOptions) error {
	return c.setErr
}

func (c *fakeUserTokenClient) RemoveNode(context.Context, ypath.YPath, *yt.RemoveNodeOptions) error {
	return nil
}

func (c *fakeUserTokenClient) IssueToken(context.Context, string, string, *yt.IssueTokenOptions) (string, error) {
	return c.issuedToken, nil
}

func (c *fakeUserTokenClient) RevokeToken(_ context.Context, _ string, _ string, token string, _ *yt.RevokeTokenOptions) error {
	c.revoked = append(c.revoked, token)
	return nil
}
