# The users and groups listed in members must already exist.
resource "ytsaurus_group" "developers" {
  name    = "project-developers"
  members = ["alice", "bob", "platform-team"]
}

# An explicit empty set ensures that the group has no members.
resource "ytsaurus_group" "empty" {
  name    = "empty-group"
  members = []
}

# Omitting members leaves membership management to other resources or tools.
resource "ytsaurus_group" "external_membership" {
  name = "external-membership"
}
