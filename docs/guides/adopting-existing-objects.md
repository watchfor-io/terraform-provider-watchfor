---
page_title: "Adopting existing WatchFor objects"
subcategory: ""
description: |-
  Find the monitors, alert rules, channels and other objects an organization already has with terraform query, generate their configuration, and import them with an empty plan.
---

# Adopting existing WatchFor objects

An organization that has used the dashboard for a while has monitors, alert rules, contact groups and channels that no configuration knows about. Terraform 1.14 and later can find them and write their configuration: every resource below has a **list resource**, and `terraform query` turns what it finds into `resource` and `import` blocks. The plan after that imports the objects and changes nothing.

| List resource | Filters |
| --- | --- |
| [`watchfor_http_monitor`](../list-resources/http_monitor.md), [`watchfor_dns_monitor`](../list-resources/dns_monitor.md), … (one per monitor type) | `name_prefix`, `tag` |
| [`watchfor_alert_rule`](../list-resources/alert_rule.md) | `monitor_ids`, `monitor_name_prefix`, `monitor_tag`, `system` |
| [`watchfor_notification_channel`](../list-resources/notification_channel.md) | `name_prefix`, `type`, `is_default` |
| [`watchfor_contact`](../list-resources/contact.md) | `name_prefix` |
| [`watchfor_contact_group`](../list-resources/contact_group.md) | `name_prefix`, `is_default` |
| [`watchfor_maintenance_window`](../list-resources/maintenance_window.md) | `name_prefix` |
| [`watchfor_status_page`](../list-resources/status_page.md) | `name_prefix` |
| [`watchfor_on_call_schedule`](../list-resources/on_call_schedule.md) | `name_prefix` |
| [`watchfor_escalation_policy`](../list-resources/escalation_policy.md) | `name_prefix` |
| [`watchfor_home_settings`](../list-resources/home_settings.md), [`watchfor_home_alerting`](../list-resources/home_alerting.md) | `name_prefix` (of the home) |
| [`watchfor_sandbox_group`](../list-resources/sandbox_group.md) | `name_prefix` |

Hosts, keys and alert rules of groups of sandboxes, variables, status page components and announcements, on-call overrides, report schedules and the organization's defaults are imported with `import` blocks; see [Importing existing objects](importing.md).

## 1. Say what to look for

A query file ends in `.tfquery.hcl` and sits next to the configuration, which needs nothing but the provider. Each `list` block names a list resource and its filters. This one finds everything of the shop team, whose objects are named `shop-…`:

```terraform
# adopt.tfquery.hcl: everything of the "shop" team, found by name prefix.
# `terraform query -generate-config-out=shop.tf` writes a resource block and
# an import block for each object found.

# Monitors are listed per type: one block for each type the team uses (the
# `watchfor_monitors` data source says which types exist).
list "watchfor_http_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_api_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_alert_rule" "shop" {
  provider = watchfor

  config {
    monitor_name_prefix = "shop-"
  }
}

list "watchfor_contact" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_contact_group" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_notification_channel" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_maintenance_window" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_sandbox_group" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_status_page" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_on_call_schedule" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_escalation_policy" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}
```

## 2. Look

```shell
terraform query
```

```
list.watchfor_http_monitor.shop     id=0b0f4a52-…,organization_id=3f2a1c4e-…                 shop-checkout
list.watchfor_alert_rule.shop       id=7c1d2e3f-…,monitor_id=0b0f4a52-…,organization_id=…   shop-checkout: Availability Check
list.watchfor_contact.shop          id=5f0c1d1e-…,organization_id=3f2a1c4e-…                 shop-oncall <oncall@example.com>
…
```

Each line is one object: its identity (the IDs that import it) and a name for people. Nothing is written and nothing is changed. Narrow the filters until the list is what you want to manage.

## 3. Generate the configuration

```shell
terraform query -generate-config-out=shop.tf
```

`shop.tf` gets a `resource` block and an `import` block for every object found. The import blocks use the object's identity:

```terraform
resource "watchfor_http_monitor" "shop_0" {
  provider                = watchfor
  name                    = "shop-checkout"
  target                  = "https://shop.example.com/checkout"
  interval                = 60

  settings {
    method          = "HEAD" # only the settings that differ from the server's defaults
    timeout_seconds = 10
  }
}

import {
  to       = watchfor_http_monitor.shop_0
  provider = watchfor
  identity = {
    id              = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"
    organization_id = "3f2a1c4e-8b7d-4e6f-9a0b-1c2d3e4f5a6b"
  }
}
```

## 4. Plan and import

```shell
terraform plan
```

```
Plan: 11 to import, 0 to add, 0 to change, 0 to destroy.
```

Nothing but imports: the generated configuration is what the objects are. This is what the provider's end-to-end tests check against the real API for every list resource. Then:

```shell
terraform apply
terraform plan   # No changes.
```

## 5. Make it yours

Generated configuration is a starting point:

- **Rename** the resources (`shop_0` → `checkout`). Before the import, just edit the names. After it, add a `moved` block per rename so that Terraform keeps the object.
- **Replace IDs with references**: `monitor_id = watchfor_http_monitor.checkout.id` instead of the UUID, so that the dependencies are visible to Terraform.
- **Delete settings you do not want to manage.** A removed argument hands the setting back to WatchFor: the next apply resets it to the server's default once.
- **Remove the `import` blocks** after the apply, or keep them: an import block for an object that is already in the state does nothing.

## What to watch

- **The organization's default contact group and default notification channel cannot be deleted.** A configuration that manages them cannot be destroyed as a whole. `is_default = false` in the list block leaves them out; which object is the default is managed with [`watchfor_default_contact_group`](../resources/default_contact_group.md) and [`watchfor_default_notification_channel`](../resources/default_notification_channel.md).
- **Default alert rules** come with `adopt_system_rule = true`. Keep it: destroying such a rule switches it off, because a system rule cannot be deleted. `system = false` lists only the rules that were added to monitors.
- **Credentials are not found.** WatchFor never returns them: generated channels and monitors have none, and keep the credentials stored in WatchFor until the configuration sets them (preferably with the write-only `_wo` attributes). A channel's webhook address comes out as `__redacted__`, which the API reads as "keep what is stored".
- **The identity carries the organization.** An import block whose `organization_id` is not the organization of the provider's API key is refused, so configuration generated against one organization cannot be imported into another by mistake.
- **Cost.** `terraform query` without `-generate-config-out` lists: one request per page of up to 100 objects. Generating configuration also reads each object as an import would. Monitors and alert rules come from the bulk read (pages of 100 monitors with their rules); every other object costs one request. These requests count against the key's limit; see [Rate limits](rate-limits.md).

## OpenTofu, and Terraform before 1.14

`terraform query` and list resources need Terraform 1.14. OpenTofu (1.13 and earlier) and Terraform 1.12 and 1.13 import by identity instead: write one `import` block per object, with the identity the list resource would print, and let `plan` generate the configuration.

```terraform
import {
  to = watchfor_http_monitor.checkout
  identity = {
    id = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"
  }
}

import {
  to = watchfor_notification_channel.ops
  identity = {
    id = 500
  }
}
```

```shell
tofu plan -generate-config-out=generated.tf
tofu apply
tofu plan   # No changes.
```

`organization_id` may be left out of an identity: it is then the provider's organization. OpenTofu's configuration generation (seen with 1.13) fails with `Invalid expression` for an SEO monitor whose `seo.expect` is set; write that monitor's configuration by hand. The IDs are in the dashboard and in the data sources (`watchfor_monitors`, which also says each monitor's type and so its resource, `watchfor_notification_channels`, `watchfor_contact_groups`, `watchfor_status_pages`, `watchfor_on_call_schedules`, `watchfor_escalation_policies`, …). Import by `id` works as well, on every version; see [Importing existing objects](importing.md).

`moved` blocks between two addresses of the same resource type work on OpenTofu 1.13 as on Terraform. A `moved` block from one resource type to another is not supported by this provider on any CLI. A monitor is imported into the resource of its own type: importing an HTTP monitor's ID into `watchfor_dns_monitor` fails with a message that names the right resource.
