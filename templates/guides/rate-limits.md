---
page_title: "Rate limits"
subcategory: ""
description: |-
  How many API requests Terraform makes, how the provider stays under the API key's limit, and what to do with large configurations.
---

# Rate limits

The WatchFor API limits each API key to a number of requests per minute: 60 on most plans. The limit is per key, not per organization.

## What the provider does

- **It paces itself.** Requests go out a few at a time and then at a steady rate that stays just under the limit, so a large plan is slow rather than failing.
- **It reads the limit from the API.** Every response carries the key's limit and what is left of it (`X-RateLimit-*`). A key with a higher limit is used at that rate without configuration. When the key has no requests left, for example because another tool uses the same key, the provider waits for the window to pass.
- **It honors `Retry-After`.** A `429` is waited out and the request sent again. When the next answer is a `429` too, the wait at least doubles each time, whatever the API suggests, for up to two and a half minutes per request: a key whose minute is used up by another run is waited for, not failed on.
- **It retries only what is safe.** Reads, updates and deletes are repeated after a server error (5xx) or a network failure, up to `max_retries` times with growing pauses. A create is repeated only with an idempotency key, which makes the API answer with the result of the first attempt instead of creating a second object.

## Requests per operation

| Operation | Requests |
| --- | --- |
| Configure the provider (once per Terraform command) | 1 |
| Refresh a monitor | 1 |
| Refresh an alert rule | 1 |
| Create, update or delete a monitor | 1 (+1 when `paused` changes on an update) |
| Create an alert rule | 1 (+1 with `enabled = false`) |
| Adopt a system rule (`adopt_system_rule`) | 2 |
| Update or delete an alert rule | 1 |
| Refresh a contact, a contact group, a host or a maintenance window | 1 |
| Refresh a report schedule | 1 |
| Refresh variables | 1 for all of them |
| Create, update or delete a contact or a contact group | 1 |
| Create a host, remove it, or rotate its token | 1 |
| Create, update or delete a maintenance window | 1 (+1 for a new window with `enabled = false`; up to 3 for a destroy with `on_destroy = "end"`) |
| Create, update or destroy a report schedule | 1 |
| Create a variable | 2 |
| Update or delete a variable | 1 |
| Read `watchfor_contact_group` | 1 by `id`, 2 by `name` or `default` |
| Read `watchfor_contact_groups`, `watchfor_hosts` or `watchfor_plan` | 1 |
| Read `watchfor_locations` or `watchfor_monitor_types` | 1 |
| Read the `watchfor_monitor` data source | 1 by `id`, 2 by `name` |
| Refresh, update or delete a notification channel | 1 |
| Create a notification channel | 1 |
| Refresh `watchfor_default_notification_channel` or `watchfor_default_contact_group` | 1 (+1 list when the default has moved) |
| Refresh, create, update or delete an on-call schedule or an escalation policy | 1 |
| Refresh or create an on-call override | 1 (the refresh reads its schedule) |
| Read `watchfor_member` | 1 |
| Read `watchfor_members`, `watchfor_on_call_schedules` or `watchfor_escalation_policies` | 1 |
| Read `watchfor_on_call_schedule` or `watchfor_escalation_policy` (data source) | 1 |
| Read `watchfor_notification_channel` (data source) | 1 by `id`; by `name`, 1 per 100 channels of the organization |
| Read `watchfor_notification_channels` | 1 per 100 channels of the organization |
| Invoke `watchfor_send_test_notification` | 1 |
| Read `watchfor_organization` | 0 |
| Refresh, create, update or delete a status page, a component or an announcement | 1 each |
| Refresh a status page component order | 1 |
| Create or update a status page component order | 2 (read the page's components, write the order) |
| Destroy an announcement with `resolve_on_destroy` | 2 |
| Read `watchfor_status_page` (data source) | 1 by `id`, 2 by `slug` |
| Read `watchfor_status_pages` or `watchfor_third_party_services` | 1 |
| Read `watchfor_third_party_service` | 1 by `slug`, 2 by `name` |

A plan refreshes every resource. With 250 monitors and two rules each, that is about 750 requests: at 60 per minute, a little over 12 minutes.

Where the API supports reading monitors together with their config and alert rules, the provider uses it, in one of two ways: by ID, up to 100 monitors per request, joined as Terraform reads them in parallel (about the number of monitors divided by `-parallelism`, 10 by default); or by listing every monitor of the organization, 100 per request, after which every read of a monitor or rule is answered from the listing. The same plan of 250 monitors needs a few requests for its monitors and rules instead of 750. The provider detects the support by itself.

Which way is the `bulk_read` setting. The default, `auto`, decides from the reads as they arrive, in an organization of M monitors:

- A read that comes alone goes by ID: a `-target` of one monitor costs one request in any organization.
- Several reads read the first page of the listing. In an organization of up to 100 monitors that is all of them: one request, or two when Terraform's first read came alone.
- In a larger organization the plan's monitors are then read by ID until that would cost more than a tenth of the listing (⌈M/100⌉ requests), and then the rest of the organization is listed; below 1,000 monitors (fewer than ten pages) at once. `GET /plan` tells the provider M, once.

A configuration that manages a small part of a large organization pays for its own monitors (about one request per `-parallelism` monitors) and two or three requests more; one that manages most of it pays the listing, up to a tenth of it by ID, and one or two requests more.

```terraform
provider "watchfor" {
  bulk_read = "by_id"
}
```

`by_id` never lists the organization: for a configuration of a few thousand monitors in an organization of tens of thousands, where the listing costs more than the reads by ID. `organization` lists it on the first read: the cheapest for a configuration of nearly every monitor of the organization, and the listing can run while Terraform is still busy with the rest of the configuration. `off` reads every monitor and rule with a request of its own.

With `bulk_read = "organization"`, a plan in an organization of M monitors sends ⌈M/100⌉ listing requests and the one that configures the provider, however many monitors and rules it reads. The repository's end-to-end test `TestRefreshRequestCount` checks this for `organization` and for the default.

Notification channels are read one by one: an organization has at most 100 of them.

## Tuning

```terraform
provider "watchfor" {
  max_requests_per_minute = 30 # leave room for other tools on the same key
  max_retries             = 5
  request_timeout         = 120
  bulk_read               = "by_id" # a few thousand monitors of an organization of tens of thousands
}
```

- **Give Terraform its own API key.** The limit is per key. A key shared with scripts or CI jobs is the usual reason for waits.
- **Lower `max_requests_per_minute`** when a key has to be shared.
- **Skip the refresh when you know nothing changed outside Terraform:** `terraform plan -refresh=false`. Terraform 1.17 adds `-minimal-refresh`, which skips the refresh of objects that the plan shows as unchanged since the last apply.
- **Split very large configurations** into several root modules (per team or per environment). Each plan then refreshes only its own monitors, and the provider picks the cheaper way to read them.
- `-parallelism` does not need to be lowered: the provider's pacing, not the number of concurrent operations, decides the request rate.

## When the limit is still hit

An apply that ends with

```
Error: Could not update monitor …
… returned 429 (rate_limited): Rate limit exceeded — slow down
```

waited two and a half minutes for one request and got `429` every time. Something else is using the key heavily. Run the command again; what was applied stays applied.
