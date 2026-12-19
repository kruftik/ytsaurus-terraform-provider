package acc

import (
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	ytschema "go.ytsaurus.tech/yt/go/schema"
	"go.ytsaurus.tech/yt/go/ypath"
	"go.ytsaurus.tech/yt/go/yt"
)

// ensureTabletCell makes sure the default tablet cell bundle has at least one
// cell and is healthy, so that mount operations can complete.
func ensureTabletCell(t *testing.T) {
	t.Helper()

	var cells []string
	if err := testYTClient.ListNode(ctx, ypath.Path("//sys/tablet_cells"), &cells, nil); err != nil {
		t.Fatalf("failed to list tablet cells: %v", err)
	}
	if len(cells) == 0 {
		if _, err := testYTClient.CreateObject(ctx, yt.NodeTabletCell, nil); err != nil {
			t.Fatalf("failed to create tablet cell: %v", err)
		}
	}

	deadline := time.Now().Add(2 * time.Minute)
	for {
		var health string
		err := testYTClient.GetNode(ctx, ypath.Path("//sys/tablet_cell_bundles/default/@health"), &health, nil)
		if err == nil && health == "good" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("default tablet cell bundle did not become healthy: health=%q err=%v", health, err)
		}
		time.Sleep(2 * time.Second)
	}
}

func accCheckYTsaurusSchemaColumnCount(objectCypressPath string, want int) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		var sch ytschema.Schema
		if err := testYTClient.GetNode(ctx, ypath.Path(objectCypressPath).Attr("schema"), &sch, nil); err != nil {
			return err
		}
		if len(sch.Columns) != want {
			return fmt.Errorf("expected %d schema columns, got %d", want, len(sch.Columns))
		}
		return nil
	}
}

func accCheckYTsaurusAttributeAbsent(objectCypressPath, attributeName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ok, err := testYTClient.NodeExists(ctx, ypath.Path(objectCypressPath).Attr(attributeName), nil)
		if err != nil {
			return err
		}
		if ok {
			return fmt.Errorf("attribute %q of %q unexpectedly exists", attributeName, objectCypressPath)
		}
		return nil
	}
}

func accStoreYTsaurusNodeID(objectCypressPath string, dst *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		return testYTClient.GetNode(ctx, ypath.Path(objectCypressPath).Attr("id"), dst, nil)
	}
}

func accCheckYTsaurusNodeIDEquals(objectCypressPath string, want *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		var id string
		if err := testYTClient.GetNode(ctx, ypath.Path(objectCypressPath).Attr("id"), &id, nil); err != nil {
			return err
		}
		if id != *want {
			return fmt.Errorf("table was recreated: id %q != original id %q", id, *want)
		}
		return nil
	}
}

func TestDynamicTableResourceQueue(t *testing.T) {
	tablePath := "//tmp/tf-acc-dyntable-queue"
	var originalID string

	configCreate := fmt.Sprintf(`
resource "ytsaurus_dynamic_table" "queue" {
  path = %q
  schema = {
    columns = [
      { name = "instant", type = "string" },
      { name = "payload", type = "any" },
    ]
  }
  attributes = {
    optimize_for      = "scan"
    compression_codec = "zstd_3"
    test_marker       = "tf-acc"
  }
}`, tablePath)

	// Adds a column (alter in place), changes one attribute, drops a custom
	// one (built-in attributes like compression_codec cannot be removed).
	configAlter := fmt.Sprintf(`
resource "ytsaurus_dynamic_table" "queue" {
  path = %q
  schema = {
    columns = [
      { name = "instant", type = "string" },
      { name = "payload", type = "any" },
      { name = "source",  type = "string" },
    ]
  }
  attributes = {
    optimize_for      = "lookup"
    compression_codec = "zstd_3"
  }
}`, tablePath)

	configUnmounted := fmt.Sprintf(`
resource "ytsaurus_dynamic_table" "queue" {
  path    = %q
  mounted = false
  schema = {
    columns = [
      { name = "instant", type = "string" },
      { name = "payload", type = "any" },
      { name = "source",  type = "string" },
    ]
  }
  attributes = {
    optimize_for      = "lookup"
    compression_codec = "zstd_3"
  }
}`, tablePath)

	resource.Test(t, resource.TestCase{
		// PreCheck runs only under TF_ACC=1, keeping plain `go test` cluster-free.
		PreCheck:                 func() { ensureTabletCell(t) },
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy:             accCheckYTsaurusObjectDestroyed(tablePath),
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() + configCreate,
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusObjectExists(tablePath),
					accCheckYTsaurusBoolAttribute(tablePath, "dynamic", true),
					accCheckYTsaurusStringAttribute(tablePath, "expected_tablet_state", "mounted"),
					accCheckYTsaurusStringAttribute(tablePath, "optimize_for", "scan"),
					accCheckYTsaurusStringAttribute(tablePath, "compression_codec", "zstd_3"),
					accCheckYTsaurusStringAttribute(tablePath, "test_marker", "tf-acc"),
					accCheckYTsaurusSchemaColumnCount(tablePath, 2),
					accStoreYTsaurusNodeID(tablePath, &originalID),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + configAlter,
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusNodeIDEquals(tablePath, &originalID),
					accCheckYTsaurusSchemaColumnCount(tablePath, 3),
					accCheckYTsaurusStringAttribute(tablePath, "expected_tablet_state", "mounted"),
					accCheckYTsaurusStringAttribute(tablePath, "optimize_for", "lookup"),
					accCheckYTsaurusStringAttribute(tablePath, "compression_codec", "zstd_3"),
					accCheckYTsaurusAttributeAbsent(tablePath, "test_marker"),
				),
			},
			{
				Config: accGetYTLocalDockerProviderConfig() + configUnmounted,
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusNodeIDEquals(tablePath, &originalID),
					accCheckYTsaurusStringAttribute(tablePath, "expected_tablet_state", "unmounted"),
				),
			},
			{
				ResourceName: "ytsaurus_dynamic_table.queue",
				ImportState:  true,
				// ImportStateVerify is off: `attributes` is a managed-keys-only
				// view and cannot be reconstructed from the cluster alone.
				ImportStateVerify: false,
			},
		},
	})
}

func TestDynamicTableResourceSorted(t *testing.T) {
	tablePath := "//tmp/tf-acc-dyntable-sorted"

	config := fmt.Sprintf(`
resource "ytsaurus_dynamic_table" "sorted" {
  path = %q
  schema = {
    unique_keys = true
    columns = [
      // NB: descending sort order is rejected by yt-local for dynamic tables
      // ("not available in this context yet"), so the test sticks to ascending.
      { name = "user",  type = "string", key = true },
      { name = "rev",   type = "uint64", key = true },
      { name = "value", type = "any" },
    ]
  }
}`, tablePath)

	resource.Test(t, resource.TestCase{
		// PreCheck runs only under TF_ACC=1, keeping plain `go test` cluster-free.
		PreCheck:                 func() { ensureTabletCell(t) },
		ProtoV6ProviderFactories: ProtoV6ProviderFactories,
		CheckDestroy:             accCheckYTsaurusObjectDestroyed(tablePath),
		Steps: []resource.TestStep{
			{
				Config: accGetYTLocalDockerProviderConfig() + config,
				Check: resource.ComposeAggregateTestCheckFunc(
					accCheckYTsaurusObjectExists(tablePath),
					accCheckYTsaurusBoolAttribute(tablePath, "dynamic", true),
					accCheckYTsaurusBoolAttribute(tablePath, "sorted", true),
					accCheckYTsaurusStringAttribute(tablePath, "expected_tablet_state", "mounted"),
				),
			},
		},
	})
}
