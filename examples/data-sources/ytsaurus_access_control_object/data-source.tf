data "ytsaurus_access_control_object" "by_name" {
  namespace = "queries"
  name      = "team-analytics"
}

data "ytsaurus_access_control_object" "by_id" {
  id = data.ytsaurus_access_control_object.by_name.id
}

output "team_analytics_principal_acl" {
  value = data.ytsaurus_access_control_object.by_name.principal_acl
}
