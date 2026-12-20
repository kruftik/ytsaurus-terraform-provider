resource "ytsaurus_dynamic_table" "access_log_queue" {
  path = "//sys/admin/cypress_logs/master_access/latest"

  schema = {
    columns = [
      { name = "instant", type = "string" },
      { name = "user",    type = "string" },
      { name = "payload", type = "any" },
    ]
  }

  attributes = {
    optimize_for      = "scan"
    commit_ordering   = "strong"
    compression_codec = "zstd_3"
  }
}

resource "ytsaurus_node_value" "archive_export_destination" {
  path = "//sys/admin/cypress_logs/master_access/archive/@queue_static_export_destination"
  value = {
    originating_queue_id = ytsaurus_dynamic_table.access_log_queue.id
  }
}
