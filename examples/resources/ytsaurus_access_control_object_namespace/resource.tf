resource "ytsaurus_access_control_object_namespace" "queries" {
  name = "queries"

  acl = [
    {
      action      = "allow"
      subjects    = ["admins"]
      permissions = ["administer", "modify_children"]
    },
  ]
}
