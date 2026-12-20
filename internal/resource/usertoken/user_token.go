package usertoken

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

type userTokenResource struct {
	client userTokenClient
}

type userTokenClient interface {
	NodeExists(ctx context.Context, path ypath.YPath, options *yt.NodeExistsOptions) (bool, error)
	GetNode(ctx context.Context, path ypath.YPath, result any, options *yt.GetNodeOptions) error
	SetNode(ctx context.Context, path ypath.YPath, value any, options *yt.SetNodeOptions) error
	RemoveNode(ctx context.Context, path ypath.YPath, options *yt.RemoveNodeOptions) error
	IssueToken(ctx context.Context, user string, password string, options *yt.IssueTokenOptions) (string, error)
	RevokeToken(ctx context.Context, user string, password string, token string, options *yt.RevokeTokenOptions) error
}

type UserTokenModel struct {
	ID        types.String `tfsdk:"id"`
	User      types.String `tfsdk:"user"`
	ExpiresAt types.String `tfsdk:"expires_at"`
	CreatedAt types.String `tfsdk:"created_at"`
	Token     types.String `tfsdk:"token"`
}

const tokenExpirationTimeFormat = "2006-01-02T15:04:05.000000Z"

var (
	_ resource.Resource              = &userTokenResource{}
	_ resource.ResourceWithConfigure = &userTokenResource{}
)

func NewUserTokenResource() resource.Resource {
	return &userTokenResource{}
}

func (r *userTokenResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user_token"
}

func (r *userTokenResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "User tokens are used to authenticate requests on behalf of a YTsaurus user.\n\n" +
			"Create issues a new YTsaurus token and stores the issued token as sensitive state. " +
			"Updating `expires_at` updates/removes `expiration_time` in place. " +
			"Destroy revokes the token when the token value is available.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "SHA256 hash of the issued token. The corresponding token node is located under //sys/cypress_tokens.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"user": schema.StringAttribute{
				Required:    true,
				Description: "YTsaurus user name that owns this token.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"expires_at": schema.StringAttribute{
				Optional:    true,
				Description: "UTC microsecond timestamp until which the token should be valid, in 2006-01-02T15:04:05.000000Z format. The provider writes it to the YTsaurus token node as expiration_time and updates it in place. The value must not be earlier than the current time.",
			},
			"created_at": schema.StringAttribute{
				Computed:    true,
				Description: "Token creation time from the YTsaurus token node creation_time attribute.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"token": schema.StringAttribute{
				Computed:    true,
				Sensitive:   true,
				Description: "Issued YTsaurus token.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *userTokenResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.client = req.ProviderData.(yt.Client)
}

func (r *userTokenResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan UserTokenModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	expirationTime, err := tokenExpirationTime(plan.ExpiresAt)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating user token",
			err.Error(),
		)
		return
	}

	token, err := r.client.IssueToken(ctx, plan.User.ValueString(), "", nil)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating user token",
			fmt.Sprintf(
				"Could not issue token for user %q, unexpected error: %q",
				plan.User.ValueString(),
				err.Error(),
			),
		)
		return
	}

	tokenHash := tokenSHA256(token)
	if expirationTime != "" {
		if err := r.client.SetNode(ctx, tokenNodePath(tokenHash).Attr("expiration_time"), expirationTime, nil); err != nil {
			revokeErr := r.client.RevokeToken(ctx, plan.User.ValueString(), "", token, nil)
			errorMessage := fmt.Sprintf(
				"Could not set expiration_time for token %q, unexpected error: %q",
				tokenHash,
				err.Error(),
			)
			if revokeErr != nil {
				errorMessage += fmt.Sprintf(". Also could not revoke issued token, unexpected error: %q", revokeErr.Error())
			}
			resp.Diagnostics.AddError("Error creating user token", errorMessage)
			return
		}
	}

	createdAt, err := r.readTokenCreatedAt(ctx, tokenHash)
	if err != nil {
		revokeErr := r.client.RevokeToken(ctx, plan.User.ValueString(), "", token, nil)
		errorMessage := fmt.Sprintf(
			"Could not read creation_time for token %q, unexpected error: %q",
			tokenHash,
			err.Error(),
		)
		if revokeErr != nil {
			errorMessage += fmt.Sprintf(". Also could not revoke issued token, unexpected error: %q", revokeErr.Error())
		}
		resp.Diagnostics.AddError("Error creating user token", errorMessage)
		return
	}

	plan.ID = types.StringValue(tokenHash)
	plan.CreatedAt = types.StringValue(createdAt)
	if expirationTime != "" {
		plan.ExpiresAt = types.StringValue(expirationTime)
	}
	plan.Token = types.StringValue(token)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *userTokenResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state UserTokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := tokenNodePath(state.ID.ValueString())
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading user token",
			fmt.Sprintf(
				"Could not check token %q, unexpected error: %q",
				state.ID.ValueString(),
				err.Error(),
			),
		)
		return
	}
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}

	var user string
	if err := r.client.GetNode(ctx, p.Attr("user"), &user, nil); err != nil {
		resp.Diagnostics.AddError(
			"Error reading user token",
			fmt.Sprintf(
				"Could not read token %q user attribute, unexpected error: %q",
				state.ID.ValueString(),
				err.Error(),
			),
		)
		return
	}
	state.User = types.StringValue(user)

	createdAt, err := r.readTokenCreatedAt(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading user token",
			fmt.Sprintf(
				"Could not read token %q creation_time attribute, unexpected error: %q",
				state.ID.ValueString(),
				err.Error(),
			),
		)
		return
	}
	state.CreatedAt = types.StringValue(createdAt)

	expiresAt, err := r.readTokenExpiresAt(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading user token",
			fmt.Sprintf(
				"Could not read token %q expiration_time attribute, unexpected error: %q",
				state.ID.ValueString(),
				err.Error(),
			),
		)
		return
	}
	state.ExpiresAt = expiresAt

	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *userTokenResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan UserTokenModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state UserTokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !plan.User.Equal(state.User) {
		resp.Diagnostics.AddError(
			"Error updating user token",
			"User cannot be changed in place. Terraform should have planned a replacement.",
		)
		return
	}

	p := tokenNodePath(state.ID.ValueString())
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating user token",
			fmt.Sprintf(
				"Could not check token %q, unexpected error: %q",
				state.ID.ValueString(),
				err.Error(),
			),
		)
		return
	}
	if !ok {
		resp.Diagnostics.AddError(
			"Error updating user token",
			fmt.Sprintf("Token node %q does not exist", p.String()),
		)
		return
	}

	expirationTime, err := r.updateTokenExpirationTime(ctx, state.ID.ValueString(), plan.ExpiresAt)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating user token",
			err.Error(),
		)
		return
	}

	createdAt, err := r.readTokenCreatedAt(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating user token",
			fmt.Sprintf(
				"Could not read token %q creation_time attribute, unexpected error: %q",
				state.ID.ValueString(),
				err.Error(),
			),
		)
		return
	}

	plan.ID = state.ID
	plan.CreatedAt = types.StringValue(createdAt)
	if expirationTime != "" {
		plan.ExpiresAt = types.StringValue(expirationTime)
	}
	plan.Token = state.Token
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *userTokenResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state UserTokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	p := tokenNodePath(state.ID.ValueString())
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting user token",
			fmt.Sprintf(
				"Could not check token %q, unexpected error: %q",
				state.ID.ValueString(),
				err.Error(),
			),
		)
		return
	}
	if !ok {
		return
	}

	if state.Token.IsNull() || state.Token.IsUnknown() {
		if err := r.client.RemoveNode(ctx, p, nil); err != nil {
			resp.Diagnostics.AddError(
				"Error deleting user token",
				fmt.Sprintf(
					"Could not remove token node %q, unexpected error: %q",
					p.String(),
					err.Error(),
				),
			)
		}
		return
	}

	if err := r.client.RevokeToken(ctx, state.User.ValueString(), "", state.Token.ValueString(), nil); err != nil {
		resp.Diagnostics.AddError(
			"Error deleting user token",
			fmt.Sprintf(
				"Could not revoke token %q for user %q, unexpected error: %q",
				state.ID.ValueString(),
				state.User.ValueString(),
				err.Error(),
			),
		)
	}
}

func (r *userTokenResource) readTokenCreatedAt(ctx context.Context, tokenHash string) (string, error) {
	var createdAt string
	if err := r.client.GetNode(ctx, tokenNodePath(tokenHash).Attr("creation_time"), &createdAt, nil); err != nil {
		return "", err
	}
	return createdAt, nil
}

func (r *userTokenResource) readTokenExpiresAt(ctx context.Context, tokenHash string) (types.String, error) {
	p := tokenNodePath(tokenHash).Attr("expiration_time")
	ok, err := r.client.NodeExists(ctx, p, nil)
	if err != nil {
		return types.StringNull(), err
	}
	if !ok {
		return types.StringNull(), nil
	}

	var expiresAt string
	if err := r.client.GetNode(ctx, p, &expiresAt, nil); err != nil {
		return types.StringNull(), err
	}
	return types.StringValue(expiresAt), nil
}

func (r *userTokenResource) updateTokenExpirationTime(ctx context.Context, tokenHash string, expiresAt types.String) (string, error) {
	expirationTime, err := tokenExpirationTime(expiresAt)
	if err != nil {
		return "", err
	}

	p := tokenNodePath(tokenHash).Attr("expiration_time")
	if expirationTime == "" {
		ok, err := r.client.NodeExists(ctx, p, nil)
		if err != nil {
			return "", fmt.Errorf("could not check token %q expiration_time attribute, unexpected error: %q", tokenHash, err.Error())
		}
		if !ok {
			return "", nil
		}
		if err := r.client.RemoveNode(ctx, p, nil); err != nil {
			return "", fmt.Errorf("could not remove expiration_time for token %q, unexpected error: %q", tokenHash, err.Error())
		}
		return "", nil
	}

	if err := r.client.SetNode(ctx, p, expirationTime, nil); err != nil {
		return "", fmt.Errorf("could not set expiration_time for token %q, unexpected error: %q", tokenHash, err.Error())
	}

	return expirationTime, nil
}

func tokenExpirationTime(expiresAt types.String) (string, error) {
	return tokenExpirationTimeAt(expiresAt, time.Now())
}

func tokenExpirationTimeAt(expiresAt types.String, now time.Time) (string, error) {
	if expiresAt.IsNull() {
		return "", nil
	}
	if expiresAt.IsUnknown() {
		return "", fmt.Errorf("expires_at must be known before the token can be applied")
	}

	expirationTime, err := time.Parse(tokenExpirationTimeFormat, expiresAt.ValueString())
	if err != nil {
		return "", fmt.Errorf("expires_at must use UTC microsecond timestamp format %s, got %q", tokenExpirationTimeFormat, expiresAt.ValueString())
	}

	if expirationTime.Before(now) {
		return "", fmt.Errorf("expires_at must not be earlier than the current time, got %q", expiresAt.ValueString())
	}

	return expirationTime.UTC().Format(tokenExpirationTimeFormat), nil
}

func tokenSHA256(token string) string {
	tokenHash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(tokenHash[:])
}

func tokenNodePath(tokenHash string) ypath.Path {
	return ypath.Path(fmt.Sprintf("//sys/cypress_tokens/%s", tokenHash))
}
