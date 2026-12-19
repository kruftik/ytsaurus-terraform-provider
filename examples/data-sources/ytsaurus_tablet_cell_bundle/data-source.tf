data "ytsaurus_tablet_cell_bundle" "by_name" {
  name = "default"
}

data "ytsaurus_tablet_cell_bundle" "by_id" {
  id = data.ytsaurus_tablet_cell_bundle.by_name.id
}

output "changelog_account" {
  value = data.ytsaurus_tablet_cell_bundle.by_name.options.changelog_account
}
