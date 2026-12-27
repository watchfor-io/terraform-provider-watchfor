---
page_title: "WatchFor Provider"
description: |-
  Manage WatchFor uptime and infrastructure monitoring as code: monitors of every type and their alert rules.
---

# WatchFor Provider

The WatchFor provider manages [WatchFor](https://watchfor.io) uptime and infrastructure monitoring as code.

- Monitors: one resource per monitor type, 35 in all — [`watchfor_http_monitor`](resources/http_monitor.md), [`watchfor_api_monitor`](resources/api_monitor.md), [`watchfor_dns_monitor`](resources/dns_monitor.md), [`watchfor_ssl_monitor`](resources/ssl_monitor.md), [`watchfor_heartbeat_monitor`](resources/heartbeat_monitor.md), [`watchfor_playwright_monitor`](resources/playwright_monitor.md), … ([all types](guides/monitor-types.md)). Each has the attributes every monitor has and a typed `settings` block with its own settings only; a misspelled or wrong setting is an error at `terraform validate`.
- [`watchfor_alert_rule`](resources/alert_rule.md) — the conditions that open incidents, including the default rules every monitor is created with.
- [`watchfor_notification_channel`](resources/notification_channel.md) — where incidents are delivered: Slack, email, PagerDuty, a webhook and 12 more, each with typed settings.
- [`watchfor_contact`](resources/contact.md) and [`watchfor_contact_group`](resources/contact_group.md) — who is notified.
- [`watchfor_on_call_schedule`](resources/on_call_schedule.md), [`watchfor_escalation_policy`](resources/escalation_policy.md) and [`watchfor_on_call_override`](resources/on_call_override.md) — who is on call, who is paged in which order, and planned cover.
- [`watchfor_default_notification_channel`](resources/default_notification_channel.md) and [`watchfor_default_contact_group`](resources/default_contact_group.md) — which channel and which group are the organization's defaults.
- [`watchfor_maintenance_window`](resources/maintenance_window.md) — planned work, once or recurring, during which alerts are muted.
- [`watchfor_variable`](resources/variable.md) — organization variables and secrets that checks read by name.
- [`watchfor_host`](resources/host.md) — servers that run the WatchFor agent, with the agent's token.
- [`watchfor_home_settings`](resources/home_settings.md) and [`watchfor_home_alerting`](resources/home_alerting.md) — the settings of a Home Assistant home, and who is told about what in it. The home itself is registered by Home Assistant. See [Homes](guides/homes.md).
- [`watchfor_sandbox_group`](resources/sandbox_group.md) and [`watchfor_sandbox_key`](resources/sandbox_key.md) — groups of short-lived sandboxes that report from inside, and the keys that let them report. The sandboxes appear by themselves. See [Sandboxes](guides/sandboxes.md).
- [`watchfor_report_schedule`](resources/report_schedule.md) — who gets the weekly and the monthly report.
- [`watchfor_locations`](data-sources/locations.md) — the probe locations monitors run from.
- [`watchfor_monitor`](data-sources/monitor.md) (data source) — one monitor with its status and full config; [`watchfor_monitors`](data-sources/monitors.md) — the monitors of a type, a tag or a name prefix. Both find monitors of every type and say which type each is.
- [`watchfor_monitor_types`](data-sources/monitor_types.md) — the monitor type catalog.
- [`watchfor_notification_channel`](data-sources/notification_channel.md) and [`watchfor_notification_channels`](data-sources/notification_channels.md) (data sources) — one channel, or all of them.
- [`watchfor_contact_group`](data-sources/contact_group.md), [`watchfor_contact_groups`](data-sources/contact_groups.md), [`watchfor_hosts`](data-sources/hosts.md), [`watchfor_organization`](data-sources/organization.md) and [`watchfor_plan`](data-sources/plan.md) — what exists in the organization, and the limits of its plan.
- [`watchfor_member`](data-sources/member.md), [`watchfor_members`](data-sources/members.md), [`watchfor_on_call_schedule`](data-sources/on_call_schedule.md), [`watchfor_on_call_schedules`](data-sources/on_call_schedules.md), [`watchfor_escalation_policy`](data-sources/escalation_policy.md) and [`watchfor_escalation_policies`](data-sources/escalation_policies.md) (data sources) — the people of the organization, and who is on call right now.
- [`watchfor_home`](data-sources/home.md) and [`watchfor_homes`](data-sources/homes.md) (data sources) — one Home Assistant home with its checks, or all homes.
- [`watchfor_sandbox_group`](data-sources/sandbox_group.md) and [`watchfor_sandbox_groups`](data-sources/sandbox_groups.md) (data sources) — one group of sandboxes with its keys and what its sandboxes report, or all groups.
- Actions (Terraform 1.14 and later): [`watchfor_check_now`](actions/check_now.md) runs a check now and can fail the apply when the target is unreachable; [`watchfor_pause_monitors`](actions/pause_monitors.md) and [`watchfor_resume_monitors`](actions/resume_monitors.md) pause and resume monitors by ID or tag; [`watchfor_complete_maintenance_window`](actions/complete_maintenance_window.md) ends a running window; [`watchfor_send_test_notification`](actions/send_test_notification.md) sends a test through a channel and fails the apply when it is not delivered. See [Actions](guides/actions.md).
- List resources (Terraform 1.14 and later, `terraform query`) for the monitors of each type, alert rules, notification channels, contacts, contact groups, maintenance windows, status pages, on-call schedules, escalation policies, homes and groups of sandboxes: find what an organization already has and generate its configuration. See [Adopting existing WatchFor objects](guides/adopting-existing-objects.md).
- [`watchfor_status_page`](resources/status_page.md), [`watchfor_status_page_component`](resources/status_page_component.md) and [`watchfor_status_page_component_order`](resources/status_page_component_order.md) — a status page built from monitors, by ID or by tag, and from the status pages of the services you depend on, with its components in order.
- [`watchfor_status_page_announcement`](resources/status_page_announcement.md) — a notice on a status page that follows a change you roll out.
- [`watchfor_status_page`](data-sources/status_page.md) (data source) and [`watchfor_status_pages`](data-sources/status_pages.md) — existing status pages, by ID or slug.
- [`watchfor_third_party_service`](data-sources/third_party_service.md) and [`watchfor_third_party_services`](data-sources/third_party_services.md) — the external services a status page component can mirror, with their component names.

It works with Terraform 1.11 and later and OpenTofu 1.11 and later. Import by identity needs Terraform or OpenTofu 1.12; actions and `terraform query` need Terraform 1.14.

## Example Usage

```terraform
terraform {
  required_version = ">= 1.11"

  required_providers {
    watchfor = {
      source  = "watchfor-io/watchfor"
      version = "~> 0.1"
    }
  }
}

# The API key is read from the WATCHFOR_API_KEY environment variable, which
# keeps it out of the configuration and out of version control.
provider "watchfor" {}
```

## Authentication

Create an API key in the WatchFor dashboard under **Settings → API keys** and give it to the provider in the `WATCHFOR_API_KEY` environment variable:

```shell
export WATCHFOR_API_KEY="wf_live_…"
terraform plan
```

A key belongs to one organization; that is the organization the provider manages. Managing resources needs a key with the `write` scope. A `read` key is enough for data sources and for `terraform plan`; an apply with it fails with an error that says so.

The key can also be set with the `api_key` attribute. Do not write it into a configuration file: pass it through a variable marked `sensitive`, or use the environment variable.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `api_key` (String, Sensitive) API key of the organization to manage (Settings → API keys), with the `write` scope for anything but data sources. Can also be set with the `WATCHFOR_API_KEY` environment variable, which keeps the key out of the configuration.
- `base_url` (String) Root URL of the API. Defaults to `https://watchfor.io/api/v1`; can also be set with `WATCHFOR_API_URL`. It must use https; http is accepted only for `localhost`.
- `bulk_read` (String) How a refresh reads monitors and their alert rules, in an organization of M monitors and a plan that reads N of them. `auto` (the default) decides from the reads as they arrive. A read that comes alone goes by ID: a `-target` of one monitor costs one request. Several read the first page of the organization's listing (100 monitors with their settings and rules): up to 100 monitors, that is all of them, one request in all, or two when Terraform's first read came alone. In a larger organization the monitors of the plan are then read by ID, joined as Terraform reads them in parallel (about N divided by `-parallelism` requests), until that would cost more than a tenth of the listing, ⌈M/100⌉ requests; then the rest of the organization is listed. Below 1,000 monitors (fewer than ten pages) that happens at once. Either way it costs `GET /plan` once, and a read by ID more when the first read came alone: a plan of a small part of a large organization pays about N/10 requests and two or three more, a plan of most of it ⌈M/100⌉ requests, up to a tenth of that by ID, and one or two more. `organization`: the organization is listed on the first read, ⌈M/100⌉ requests whatever N is; the cheapest for a configuration that manages most of the organization. `by_id`: the organization is never listed; for a state of a few thousand monitors in an organization of tens of thousands. `off`: one request per monitor and per rule. See the [Rate limits](guides/rate-limits.md) guide.
- `max_requests_per_minute` (Number) Upper bound on API requests per minute. By default the provider stays just under the limit the API reports for the key (60 per minute on most plans) and waits instead of failing. Set a lower number when the same key is used by other tools at the same time.
- `max_retries` (Number) How many times a request is retried after a server error (5xx) or a network failure. Defaults to `3`; `0` disables retries. Only requests that are safe to repeat are retried. Waiting out a rate limit (429) does not count.
- `organization_id` (String) ID of the organization to act on, sent as the `X-WatchFor-Organization` header. Needed only with an OAuth access token whose user belongs to several organizations; an API key always acts on its own organization. Can also be set with `WATCHFOR_ORGANIZATION_ID`.
- `request_timeout` (Number) Timeout of a single API request in seconds. Defaults to `60`.

## Environment variables

| Variable | Attribute | Purpose |
| --- | --- | --- |
| `WATCHFOR_API_KEY` | `api_key` | The API key. |
| `WATCHFOR_API_URL` | `base_url` | Root URL of the API, for a non-production system. |
| `WATCHFOR_ORGANIZATION_ID` | `organization_id` | The organization an OAuth access token acts on. |

An attribute set in the configuration wins over its environment variable.

## How the provider behaves

- **A second plan is empty.** State holds what the configuration says, not what the API echoes. Attributes you leave out keep the server's default and are not tracked, so a default never shows as a change. If the API stores a value differently from how it was written, the apply fails and names the stored form instead of leaving a permanent difference.
- **Credentials stay out of state** when you use the write-only attributes (`<name>_wo`). The API never returns a credential, and the provider never tries to read one back. See [State and secrets](guides/state-and-secrets.md).
- **Everything can be imported**, by ID or by identity, and what exists can be found with `terraform query`. See [Importing existing objects](guides/importing.md) and [Adopting existing WatchFor objects](guides/adopting-existing-objects.md).
- **Rate limits are handled.** The provider stays under the API key's request limit, waits when the API asks it to and retries only what is safe to repeat. See [Rate limits](guides/rate-limits.md).
- **No telemetry.** The provider talks to the WatchFor API and to nothing else.

## Guides

- [Monitor types](guides/monitor-types.md) — target format, alert metrics and default rules of every type.
- [Web and API monitors](guides/monitors-web.md)
- [Browser and page monitors](guides/monitors-browser.md)
- [Network monitors](guides/monitors-network.md)
- [Certificate, domain and reputation monitors](guides/monitors-security.md)
- [Email monitors](guides/monitors-email.md)
- [File transfer monitors](guides/monitors-files.md)
- [Heartbeat and cron monitors](guides/monitors-heartbeat.md)
- [Many monitors from one variable](guides/monitors-from-a-map.md)
- [Alert routing](guides/alert-routing.md) — from a failed check to a message: rules, monitors, contact groups, channels.
- [On-call](guides/on-call.md) — page a person: members, schedules, escalation policies.
- [A status page as code](guides/status-page.md)
- [Homes](guides/homes.md) — Home Assistant homes: what Terraform manages, one set of rules for many homes.
- [Sandboxes](guides/sandboxes.md) — groups of sandboxes: where the key belongs, and their alert rules.
- [Actions](guides/actions.md) — checks, pauses and maintenance on demand, and when to use an action instead of an attribute.
- [State and secrets](guides/state-and-secrets.md)
- [Importing existing objects](guides/importing.md) — import IDs and identities.
- [Adopting existing WatchFor objects](guides/adopting-existing-objects.md) — `terraform query`, generated configuration, an empty plan.
- [Large organizations](guides/large-organizations.md) — one resource per monitor, no references between large `for_each` resources, several states, plan time and memory.
- [Rate limits](guides/rate-limits.md)
