---
page_title: "State and secrets"
subcategory: ""
description: |-
  What the provider stores in the Terraform state, what it never stores, and how to pass credentials of monitors without them ending up there.
---

# State and secrets

Terraform keeps a copy of every managed object in its state. This page says what of a WatchFor configuration ends up there, and how to keep credentials out.

**Treat the state as secret in any case.** Use a backend that encrypts it and restricts who can read it. Even a configuration without a single password has values in state that should not be public (see "Heartbeat tokens" below).

## What is stored, and what never is

| Value | In the plan and state? |
| --- | --- |
| Attributes you set (`name`, `target`, settings of the type, …) | Yes, as written. |
| Settings you do not set | No. The provider does not track server defaults. |
| A credential given in a write-only attribute (`<name>_wo`) | **No.** Sent to the API during apply, never written to the plan or the state. |
| A credential given in the plain attribute (`password`, `bearer_token`, …) | **Yes**, marked sensitive: hidden in output, readable in the state file. |
| `<name>_wo_version` | Yes. A number; it reveals nothing. |
| Credentials as stored by WatchFor | Never read. The API returns `[redacted]` for them and the provider does not ask. |
| A request body | **No** with `request_body_wo`; with `request_body`, sensitive in the state. Never read back: the API masks it. |
| A header or gRPC metadata `value` | Yes, as written and not marked sensitive (see [Header and metadata values](#header-and-metadata-values)). The API masks a credential header's value on read; the provider keeps your value. |
| A header or gRPC metadata value given as `value_wo` | **No.** Sent to the API during apply, never written to the plan or the state. |
| `ping_url` of a heartbeat monitor | Yes, marked sensitive: it contains the monitor's token. The resource has no `target`, which would contain it too. |
| A credential of a notification channel (`webhook_url`, `token`, `api_key`, …) | As for monitors: not with `<name>_wo`, sensitive in the state with the plain attribute. Never read from the API. |
| `url` of a webhook channel, `server_url` of an ntfy or gotify channel | What you wrote. The API masks these addresses on read; the provider keeps your value. |
| `token` of a `watchfor_host` | Yes, marked sensitive. The API returns the agent's token once and cannot return it again. |
| `key` of a `watchfor_sandbox_key` | Yes, marked sensitive. The API returns the key once and cannot return it again. |
| `value` of a `watchfor_variable` | Yes, marked sensitive. A secret given as `value_wo` is not stored. |
| The provider's `api_key` | Not in state. Sensitive in the configuration; best given as `WATCHFOR_API_KEY`. |

## Write-only attributes

Every credential of a monitor has three attributes. For the password of a mailbox:

| Attribute | Purpose |
| --- | --- |
| `password_wo` | The credential, write-only. |
| `password_wo_version` | A number you change to send `password_wo` again. |
| `password` | The credential, sensitive and stored in state. For CLI versions without write-only attributes. |

```terraform
variable "mailbox_password" {
  type      = string
  sensitive = true
}

resource "watchfor_imap_monitor" "imap" {
  name      = "Mailbox access"
  target    = "imap.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    username            = "probe@example.com"
    password_wo         = var.mailbox_password
    password_wo_version = 1
  }
}
```

How it behaves:

- `password_wo` is sent when the monitor is created.
- Terraform cannot compare a value it does not keep, so **a new value alone is not a change**. Change `password_wo_version` (1 → 2) to send the credential again, for example after rotating it.
- The provider also sends it again, without a version change, whenever the same apply changes the monitor's `target` or any of its settings. WatchFor requires this: a stored credential is bound to the server, port and login it was entered for.
- Removing both attributes removes the stored credential.
- `password` and `password_wo` cannot both be set. `password_wo` needs `password_wo_version`.
- With a CLI that supports write-only attributes, using `password` produces a warning that points at `password_wo`.

### Minimum versions

| | Provider | Write-only attributes (`*_wo`) |
| --- | --- | --- |
| Terraform | 1.11 | 1.11 |
| OpenTofu | 1.11 | 1.11 |

The provider is tested on Terraform 1.11, the latest Terraform and the latest OpenTofu.

## Notification channels

The credentials of a `watchfor_notification_channel` follow the same pattern: `webhook_url_wo` with `webhook_url_wo_version` for Slack, `routing_key_wo` for PagerDuty, and so on.

```terraform
resource "watchfor_notification_channel" "slack" {
  name = "Platform alerts"
  type = "slack"

  slack {
    webhook_url_wo         = var.slack_webhook_url
    webhook_url_wo_version = 1
  }
}
```

A webhook URL of Slack, Discord, Teams or Zapier is a credential: whoever has it can post. The provider treats every such URL as one.

Two things differ from monitors:

- The API masks the plain delivery addresses too (`url` of a webhook, `server_url` of ntfy and gotify), although they are not credentials. The provider keeps what the configuration says and cannot detect a change made in the dashboard.
- The API refuses to deliver a stored credential to a new address. When a setting of a channel changes, the provider sends the channel's credentials in the same request, also write-only ones, without a version change. The credential must therefore still be in the configuration (or in the variable it comes from) when an address changes.

## Organization variables

Request headers, request bodies and the authentication settings of `http`, `api` and `mcp` monitors can reference an organization variable or secret by name:

```terraform
  settings {
    request_headers = [
      { key = "X-API-Key", value = "{{ORDERS_API_KEY}}" },
    ]
  }
```

WatchFor stores `{{ORDERS_API_KEY}}` as written and resolves it when the check runs. The configuration and the state hold a name, not a secret. The variable must exist in the organization before the monitor is created: create it with [`watchfor_variable`](../resources/variable.md), whose secrets have a write-only value too, or in the dashboard (Settings → Variables).

Use this for header credentials, or the write-only form below. A literal token written into a header's `value` is in your configuration and in the state.

## Header and metadata values

Each entry of `request_headers` (HTTP, API and MCP monitors) and of `metadata` (gRPC monitors) has its value in one of two forms:

```terraform
  settings {
    request_headers = [
      { key = "Accept", value = "application/json" },
      { key = "X-API-Key", value_wo = var.orders_api_key, value_wo_version = 1 },
    ]
  }
```

- `value` is stored in the state and shown in plans, like any setting. It is **not** marked sensitive, on purpose: most header values are not secrets, and Terraform writes every sensitive value as `null` into the configuration it generates on import (`-generate-config-out`, `terraform query`), so every imported monitor with headers would come out with headers that have no value and fail validation.
- `value_wo` is write-only (Terraform 1.11 or later): sent to the API and never written to the plan or the state. It is sent with the header list: when the monitor is created, when `value_wo_version` changes, and whenever another entry of the list changes. Change `value_wo_version` to send a rotated value.

Exactly one of the two is set per entry. An imported credential header comes back as `value = "[redacted]"`, which the API reads as "keep the stored value"; replace it by `value_wo` to manage the credential from the configuration.

## Heartbeat tokens

A heartbeat monitor is reported to by calling its `ping_url`. Anyone who has the URL can report for the job. The provider marks `ping_url` sensitive, so it does not appear in plan output, and an output that exposes it must be marked `sensitive = true`:

```terraform
output "backup_ping_url" {
  value     = watchfor_heartbeat_monitor.backup.ping_url
  sensitive = true
}
```

The monitor's `target` is the path part of the same URL (`/p/<token>`) and is not marked sensitive, because for every other monitor type `target` is the address you wrote. It is in the state and shown in plans. This is one more reason to protect both.

## What the provider cannot see

- **Changes made outside Terraform to a credential.** If someone replaces a password in the dashboard, the next plan shows no difference: there is nothing to compare with.
- **Masked values.** For a request body or a credential header the provider keeps what you wrote; a change made in the dashboard is not detected.
- **After an import**, credential attributes are empty, and masked values are the literal `[redacted]`, which WatchFor reads as "keep what is stored". Applying such a configuration loses nothing. Replace `[redacted]` with the real value or a variable reference when you next change it.
