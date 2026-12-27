---
page_title: "Importing existing objects"
subcategory: ""
description: |-
  Bring monitors, alert rules and every other object that already exists in WatchFor under Terraform: import IDs, identities, generated configuration.
---

# Importing existing objects

Every resource of this provider can be imported, by ID or by identity. To find many objects at once and generate their configuration, see [Adopting existing WatchFor objects](adopting-existing-objects.md) (`terraform query`, Terraform 1.14 and later).

| Resource | Import ID | Example |
| --- | --- | --- |
| `watchfor_<type>_monitor` (`watchfor_http_monitor`, …) | `<monitor_id>`, into the resource of the monitor's type | `0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11` |
| `watchfor_alert_rule` | `<monitor_id>/<rule_id>` | `0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11/7c1d2e3f-4a5b-4c6d-8e7f-9a0b1c2d3e4f` |
| `watchfor_contact` | `<contact_id>` | `5f0c1d1e-6a53-4f0b-9c0e-2d3a4b5c6d7e` |
| `watchfor_contact_group` | `<group_id>` | `9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d` |
| `watchfor_home_settings`, `watchfor_home_alerting` | `<home_id>` | `2f6b8d1c-4e3a-4b7f-9c05-8a1d2e3f4b5c` |
| `watchfor_host` | `<host_id>` | `7d6c5b4a-3f2e-4d1c-8b0a-9f8e7d6c5b4a` |
| `watchfor_maintenance_window` | `<window_id>` | `3c2b1a09-8f7e-4d6c-9b5a-4f3e2d1c0b9a` |
| `watchfor_notification_channel` | `<channel_id>` | `500` |
| `watchfor_on_call_schedule` | `<schedule_id>` | `40` |
| `watchfor_on_call_override` | `<schedule_id>/<override_id>` | `40/44` |
| `watchfor_escalation_policy` | `<policy_id>` | `45` |
| `watchfor_default_notification_channel`, `watchfor_default_contact_group` | the word `default` | `default` |
| `watchfor_report_schedule` | `<frequency>` | `monthly` |
| `watchfor_sandbox_group` | `<group_id>` | `7d0c2f7e-52c5-4a0e-9d7e-0f6b1f6f4a11` |
| `watchfor_sandbox_key` | `<group_id>/<key_id>` | `7d0c2f7e-52c5-4a0e-9d7e-0f6b1f6f4a11/k3v9x2m7q4ab` |
| `watchfor_status_page` | `<status_page_id>` | `5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35` |
| `watchfor_status_page_announcement` | `<status_page_id>/<announcement_id>` | `5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35/8c2e7f1a-6b5d-4e39-a4c1-0d9b8a7f6e5c` |
| `watchfor_status_page_component` | `<status_page_id>/<component_id>` | `5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35/1e9a4b7c-3d2f-4a68-b5c0-7f8e6d5c4b3a` |
| `watchfor_status_page_component_order` | `<status_page_id>` | `5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35` |
| `watchfor_variable` | `<name>` | `LOGIN_EMAIL` |

IDs are UUIDs, except those of notification channels and on-call objects, which are whole numbers, and of sandbox keys, which are 12 letters and digits. A variable is imported by its name and a report schedule by its frequency. A monitor's ID is in the address of its page in the dashboard and in `GET /monitors`; a rule's ID is in `GET /monitors/{id}/alert-rules`; a channel's ID is in `GET /notification-channels` and in the `watchfor_notification_channels` data source. A status page is imported by its ID, not by its slug: the [`watchfor_status_page`](../data-sources/status_page.md) data source finds the ID by slug and lists the IDs of the page's components. See [A status page as code](status-page.md#importing-a-page-that-exists).

## Import by identity

Terraform 1.12 and later and OpenTofu 1.12 and later also import by **identity**: the same parts as the import ID, as named values, plus the organization. Each resource page shows its identity; `terraform query` prints it for every object it finds.

```terraform
import {
  to = watchfor_alert_rule.website_down
  identity = {
    monitor_id = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"
    id         = "7c1d2e3f-4a5b-4c6d-8e7f-9a0b1c2d3e4f"
  }
}
```

`organization_id` is optional: left out, it is the organization of the provider's API key, and an identity with another organization is refused. The two settings there is one of per organization, `watchfor_default_contact_group` and `watchfor_default_notification_channel`, have the organization as their whole identity.

## Import with generated configuration

Write `import` blocks and let Terraform write the resources:

```terraform
import {
  to = watchfor_http_monitor.website
  id = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"
}

import {
  to = watchfor_alert_rule.website_down
  id = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11/7c1d2e3f-4a5b-4c6d-8e7f-9a0b1c2d3e4f"
}
```

```shell
terraform plan -generate-config-out=generated.tf
terraform apply
terraform plan   # No changes.
```

The generated configuration lists every setting of the monitor that differs from the server's default; settings at their default are left out, and stay as they are. Applying it changes nothing, and the plan after it is empty. This is tested for every monitor type.

With OpenTofu (seen with 1.13), `-generate-config-out` fails with `Invalid expression` for a monitor that has `seo.expect` set, a map keyed by URL. Terraform is not affected. Write the configuration of such a monitor by hand.

You can then delete from `generated.tf` what you do not want to manage. Removing an argument hands that setting back to WatchFor: Terraform sends a reset for it once, and the server default applies from then on.

## Import with configuration you wrote

A configuration written by hand usually sets fewer attributes than the server has. An import reads only the settings that differ from the server's defaults, so a configuration that leaves out what is at its default has no difference after the import, and nothing is sent: a monitor on the defaults needs no settings block at all.

A setting that was changed in the dashboard and that the configuration does not mention shows as a change back to the default:

```
  ~ http {
      - method = "HEAD" -> null
    }
```

Applying that plan resets it. Add the setting to the configuration to keep it, or start from generated configuration, which lists exactly the settings that differ from the defaults.

## What import cannot bring

- **Credentials.** WatchFor never returns them. Credential attributes are empty after an import, and the stored credential stays in place. Add the attribute when you want Terraform to set a new value.
- **The `key` of a `watchfor_sandbox_key`.** WatchFor shows it once, when it is made. It is null after an import; the key itself keeps working.
- **Masked values.** A request body and the value of a credential header are imported as the literal `[redacted]`. WatchFor reads that as "keep what is stored", so applying it is safe.
- **`config_json`.** It is never filled by an import.
- **Credentials and delivery addresses of notification channels.** A channel's credentials are empty after an import, and a self-hosted `server_url` is the literal `__redacted__`: the API returns neither. (A webhook channel's `url` and an ntfy `topic` are credentials: empty after an import, kept on the server.) Generated configuration is valid as it is and changes nothing, which is tested for every channel type. Put the real address and the credential into the configuration when you want Terraform to manage them; that apply sends both.

## System rules

The default rules of a monitor (for example *Availability Check*) are system rules. An imported system rule has `adopt_system_rule = true`; keep that in the configuration. Destroying the resource switches the rule off, because a system rule cannot be deleted.

## Many monitors at once

`import` blocks accept `for_each` (Terraform 1.7, OpenTofu 1.7), which turns a list of IDs into imports:

```terraform
locals {
  monitors = {
    website = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"
    api     = "5e1c9d7a-2b3c-4d5e-8f90-1a2b3c4d5e6f"
  }
}

import {
  for_each = local.monitors
  to       = watchfor_http_monitor.imported[each.key]
  id       = each.value
}
```

A refresh reads monitors and their alert rules in pages of 100, however many there are; other objects cost one request each. See [Rate limits](rate-limits.md).
