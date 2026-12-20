data "ytsaurus_account" "by_name" {
  name = "analytics"
}

data "ytsaurus_account" "by_id" {
  id = data.ytsaurus_account.by_name.id
}

output "disk_space_limits" {
  value = data.ytsaurus_account.by_name.resource_limits.disk_space_per_medium
}
