---
page_title: "Large organizations"
subcategory: ""
description: |-
  Configurations of thousands of monitors: one resource per monitor, no references between instances of two large for_each resources, several states instead of one, how monitors are read, what a plan costs.
---

# Large organizations

A configuration of a few hundred monitors needs nothing special. With thousands, four things decide whether `terraform plan` stays quick and fits into the memory of a CI runner. They are the same for Terraform and OpenTofu.

## 1. One resource per monitor

Put what a monitor needs on the monitor: its settings, the status codes that count as up, and the alerting numbers that apply to all its rules.

```terraform
resource "watchfor_http_monitor" "site" {
  for_each = local.sites # name => URL

  name                   = each.key
  target                 = each.value
  locations              = local.locations
  tags                   = ["sites"]
  confirmation_threshold = 2   # every rule waits for two failed checks
  duration_window        = 120 # … and for two minutes

  settings {
    timeout_seconds       = 20
    accepted_status_codes = ["2xx", "3xx", "401"] # written into the default status rule
  }
}
```

The monitor is created with its default alert rules already as configured: `accepted_status_codes` is written into the default status rule, and `confirmation_threshold` and `duration_window` into every rule. N monitors are N resources and N requests to create.

A `watchfor_alert_rule` per monitor, to take over a default rule with `adopt_system_rule`, doubles both: twice the resources, one more request per monitor, and the reference problem of the next section. Keep `watchfor_alert_rule` for the few monitors that need a rule of their own.

## 2. Never index one large `for_each` by another per instance

```terraform
# Slow: every rule refers to its own monitor by key.
resource "watchfor_alert_rule" "slow" {
  for_each   = local.sites
  monitor_id = watchfor_http_monitor.site[each.key].id
  # …
}
```

Terraform and OpenTofu evaluate `watchfor_http_monitor.site[each.key]` by building the whole `watchfor_http_monitor.site` object for every instance of the rule. The time and memory of a plan then grow with the square of the number of instances: harmless at a few hundred, and beyond what a CI runner has at many thousands. This is Terraform's own behaviour; `terraform_data` resources show it the same way.

Build the map of IDs once, in a local value, and index that:

```terraform
locals {
  site_ids = { for name, monitor in watchfor_http_monitor.site : name => monitor.id }
}

resource "watchfor_alert_rule" "slow" {
  for_each   = local.sites
  monitor_id = local.site_ids[each.key] # grows linearly, not with the square
  # …
}
```

The same holds for a status page component or a maintenance window per monitor. A module per item (`module "site" { for_each = … }`, with the monitor and its rules inside) avoids the problem as well, because the reference stays inside one module instance.

## 3. Several states, by team, region or environment

A plan refreshes every resource of its state, and Terraform keeps all of them in memory. The time and memory of a plan grow with the size of the state, most of it Terraform's own work per resource (a state of as many `terraform_data` resources, which have no provider at all, is not much faster).

Split a large configuration into several states, by team, region or environment, with tags that match (`tags = ["team-checkout"]`). Each state plans quickly, a mistake in one cannot touch the others, and teams apply independently. Give each state its own API key: the request limit is per key (section 4). Data sources (`watchfor_monitors` by tag, `watchfor_contact_group`) connect states where needed; do not refer from one large `for_each` to another per instance (section 2).

### A much larger state

It works, with memory as the limit. The provider sets Go's garbage collector to a 50 % target unless `GOGC` is set, which keeps its own memory lower. On a runner with little memory, run Terraform with `GOGC=25`: the CLI and the provider then both collect more often, and a plan needs noticeably less memory and takes longer.

```shell
GOGC=25 terraform plan
```

An apply of thousands of new monitors is also long on Terraform's side: in a state of many thousands of resources, Terraform itself needs seconds per created resource with any provider, on top of the request limit below.

## 4. Requests: the key's limit and `bulk_read`

The API allows 60 requests a minute per key on most plans; the provider stays under it. A create is one request, so a first apply of thousands of monitors takes hours at that rate, however high `-parallelism` is. A custom plan can raise the limit; the provider reads it from the API's response headers and uses it.

A refresh is cheaper: the provider reads monitors with their settings and rules in batches of up to 100. By default (`bulk_read = "auto"`) it reads the monitors of the plan by ID, as many per request as Terraform reads at once (`-parallelism`, 10 by default), and lists the whole organization, 100 monitors per request, once that is cheaper. A `-target` of one monitor costs one request in any organization, a state that manages a small part of a large organization pays about one request per ten of its monitors and a few more, and a state of an organization of M monitors that manages most of them pays the listing, ⌈M/100⌉ requests, and up to a tenth of that on top ([Rate limits](rate-limits.md) has the exact rule).

Two values override the choice:

```terraform
provider "watchfor" {
  # A state of a few thousand monitors in an organization of tens of thousands:
  # never list the organization.
  bulk_read = "by_id"

  # A state of (nearly) every monitor of the organization: list it from the first read,
  # also while Terraform is still working through a large for_each.
  # bulk_read = "organization"
}
```

See [Rate limits](rate-limits.md) for what each operation costs.

## Checklist

- One monitor resource per monitor (`watchfor_http_monitor`, …); status codes and alerting numbers on the monitor.
- No `other_resource[each.key]` across two large `for_each` resources: a local map of IDs, or a module per item.
- Several states instead of one, by team, region or environment; one API key per state.
- `GOGC=25` for a very large state on a runner with little memory.
- `bulk_read`: the default fits most states; `by_id` for a state of a few thousand monitors in an organization of tens of thousands.
- Expect creates at the key's request limit; ask for a higher limit for a first import of thousands.
- For existing monitors, [adopt them](adopting-existing-objects.md) with generated configuration instead of creating them again.
