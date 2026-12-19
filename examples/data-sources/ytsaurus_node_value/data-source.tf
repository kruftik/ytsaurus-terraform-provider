# A node's name is its YPath. Short names are not globally unique.
data "ytsaurus_node_value" "document" {
  path = "//home/config"
}

data "ytsaurus_node_value" "by_id" {
  id = data.ytsaurus_node_value.document.id
}

data "ytsaurus_node_value" "attribute" {
  path = "//home/config/@owner"
}

data "ytsaurus_node_value" "key" {
  path = "//home/config/settings"
}

output "settings" {
  value = data.ytsaurus_node_value.key.value
}
