resource "ytsaurus_access_control_object_namespace" "queries" {
  name = "queries"
}

resource "ytsaurus_access_control_object" "team_analytics" {
  namespace = ytsaurus_access_control_object_namespace.queries.name
  name      = "team-analytics"

  principal_acl = [
    {
      action      = "allow"
      subjects    = ["analytics"]
      permissions = ["use", "read"]
    },
    {
      action      = "allow"
      subjects    = ["analytics-admins"]
      permissions = ["administer"]
    },
  ]
}
