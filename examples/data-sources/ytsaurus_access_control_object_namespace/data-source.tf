data "ytsaurus_access_control_object_namespace" "by_name" {
  name = "queries"
}

data "ytsaurus_access_control_object_namespace" "by_id" {
  id = data.ytsaurus_access_control_object_namespace.by_name.id
}

output "queries_namespace_acl" {
  value = data.ytsaurus_access_control_object_namespace.by_name.acl
}
