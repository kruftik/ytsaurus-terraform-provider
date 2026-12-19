package documentnode

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

func TestSetCreatedValueRemovesDocumentWhenSetFails(t *testing.T) {
	ctx := context.Background()
	client := &fakeDocumentClient{setErr: errors.New("set failed")}
	resource := &documentResource{client: client}

	err := resource.setCreatedValue(ctx, "document-id", "//home/document", types.DynamicValue(types.StringValue("value")))
	if err == nil {
		t.Fatal("expected error")
	}

	if len(client.removed) != 1 || client.removed[0] != "//home/document" {
		t.Fatalf("expected created document to be removed, got %v", client.removed)
	}
}

type fakeDocumentClient struct {
	setErr  error
	removed []string
}

func (c *fakeDocumentClient) CreateNode(context.Context, ypath.YPath, yt.NodeType, *yt.CreateNodeOptions) (yt.NodeID, error) {
	return yt.NodeID{}, nil
}

func (c *fakeDocumentClient) NodeExists(context.Context, ypath.YPath, *yt.NodeExistsOptions) (bool, error) {
	return true, nil
}

func (c *fakeDocumentClient) GetNode(context.Context, ypath.YPath, any, *yt.GetNodeOptions) error {
	return nil
}

func (c *fakeDocumentClient) SetNode(context.Context, ypath.YPath, any, *yt.SetNodeOptions) error {
	return c.setErr
}

func (c *fakeDocumentClient) RemoveNode(_ context.Context, p ypath.YPath, _ *yt.RemoveNodeOptions) error {
	c.removed = append(c.removed, fmt.Sprint(p))
	return nil
}
