# terraform-provider-ytsaurus

## Installation from Terraform mirror
### Example layout
- **\$HOME/.terraformrc** - Terraform configuration file.
- **$HOME/tf** - a folder with Terraform files with your infrastructure configuration.
- **$HOME/tf/providers.tf** - .tf file required providers configuration

### How to download YTsaurus terraform-provider
Run from your Terraform configuration
```
 $ cd $HOME/tf
 $ cat providers.tf
terraform {
  required_providers {
    ytsaurus = {
      source = "terraform-provider.ytsaurus.tech/ytsaurus/ytsaurus"
    }
  }
}

 $ terraform init

```
## Installation from source code
### Prerequirements

Below is a list of things you should have or configure:

* Go 1.25.8
* GOPATH environment variable
* Terraform binary
* YTsaurus main repo
* YTsaurus cluster for acceptance tests

### Example layout

- **\$HOME/.terraformrc** - Terraform configuration file.
- **\$HOME/go** - golang home, and GOPATH value.
- **\$HOME/go/src/terraform-provider-ytsaurus** - a folder with the provider's source code from github.com:ytsaurus/terraform-provider-ytsaurus.git.
- **$HOME/ytsaurus** - a folder with terraform-provider-ytsaurus checked out from github.com:ytsaurus/terraform-provider-ytsaurus.git.
- **$HOME/tf** - a folder with Terraform files with your infrastructure configuration.

### How to run tests

```
~/ytsaurus/yt/docker/local/run_local_cluster.sh
cd ~/go/src/terraform-provider-ytsaurus
make test
```

### How to install

```
cd ~/go/src/terraform-provider-ytsaurus
make install
```

### How to configure ~/.terraformrc for development and tests
Run ```make install```.

Add ```dev_overrides``` to ~/.terraformrc,
and do not run ```terraform init``` inside a directory with your .tf files.


```
 $ cat ~/.terraformrc
provider_installation {
  dev_overrides {
      "registry.terraform.io/ytsaurus/ytsaurus" = "<HOME>/go/bin"
  }
  direct {
      exclude = ["registry.terraform.io/ytsaurus/*"]
  }
}
```

## Examples

Please see \$HOME/go/src/terraform-provider-ytsaurus/examples

## Supported capabilities

Resources include users, groups, accounts, scheduler pools, tablet cell bundles, media, map nodes, links, documents, dynamic tables, object schemas, node ACLs, node values, user tokens, access control object namespaces, and access control objects.

Data sources read existing objects without changing them:

| Data source | Lookup |
| --- | --- |
| `ytsaurus_medium` | `id` or `name` |
| `ytsaurus_account` | `id` or `name` |
| `ytsaurus_tablet_cell_bundle` | `id` or `name` |
| `ytsaurus_scheduler_pool` | `id` or both `name` and `pool_tree`; includes nested pools |
| `ytsaurus_node_value` | `id` or `path`; reads node values, document keys, and attributes |
| `ytsaurus_access_control_object_namespace` | `id` or `name` |
| `ytsaurus_access_control_object` | `id` or both `namespace` and `name` |

Specify exactly one lookup method. For `ytsaurus_node_value`, the YPath identifies the node by path because short node names are not globally unique. See `examples/data-sources` for usage examples.

Provider functions include:

* `ysonencode_pretty(value)` for pretty YSON output
* `ysonencode_text(value)` for compact YSON text output
* `ysondecode(value)` for converting YSON text into Terraform values; YSON values with attributes decode to objects with `$attributes` and `$value` keys

Dynamic document and node values support primitive values, lists, and objects:

```hcl
resource "ytsaurus_document" "settings" {
  path = "//home/project/settings"
  value = {
    enabled = true
    limits  = [1, 2, 3]
  }
}

resource "ytsaurus_node_value" "attribute" {
  path      = "${ytsaurus_document.settings.path}/@owner"
  recursive = true
  value     = "team-a"
}
```

For optional dynamic fields, omitted or top-level `null` means unmanaged. For required `ytsaurus_node_value.value`, top-level `null` is written as a YTsaurus entity/null.

See `docs/resources`, `docs/data-sources`, and `docs/functions` for generated schema details.
