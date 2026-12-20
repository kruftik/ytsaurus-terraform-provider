# Name lookup also finds nested pools without specifying their parent hierarchy.
data "ytsaurus_scheduler_pool" "by_name" {
  pool_tree = "default"
  name      = "analytics"
}

data "ytsaurus_scheduler_pool" "by_id" {
  id = data.ytsaurus_scheduler_pool.by_name.id
}

output "pool_limits" {
  value = data.ytsaurus_scheduler_pool.by_name.resource_limits
}
