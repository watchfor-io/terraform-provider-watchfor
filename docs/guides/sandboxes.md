---
page_title: "Sandboxes"
subcategory: ""
description: |-
  Groups of sandboxes as code: the group, its keys and its alert rules, and where the key belongs.
---

# Sandboxes

A **sandbox** is a machine that lives for minutes: for a coding agent at E2B, a function at Modal, a job in a container. The agent `sandhopper` runs inside it and reports to a **group**. Each part has its own place:

| Who | Decides |
| --- | --- |
| Terraform | The group ([`watchfor_sandbox_group`](../resources/sandbox_group.md)), its keys ([`watchfor_sandbox_key`](../resources/sandbox_key.md)) and its alert rules ([`watchfor_alert_rule`](../resources/alert_rule.md)). |
| Your backend | Which sandboxes start. It signs a token for each one with the key. |
| The sandbox | When it appears: with its first report. No resource creates, changes or deletes a sandbox. |

## A group, its key and its rules

```terraform
resource "watchfor_sandbox_group" "agents" {
  name             = "Coding agents"
  sandbox_provider = "e2b"
}

# The backend that starts the sandboxes signs a token for each one with this
# key.
resource "watchfor_sandbox_key" "backend" {
  group_id = watchfor_sandbox_group.agents.id
  name     = "Production backend"
}

output "watchfor_key" {
  value     = watchfor_sandbox_key.backend.key
  sensitive = true
}

# A default rule, taken over: critical instead of a warning.
resource "watchfor_alert_rule" "out_of_memory" {
  monitor_id        = watchfor_sandbox_group.agents.monitor_id
  adopt_system_rule = true
  name              = "Out of Memory"
  metric            = "sandbox.oom"
  operator          = ">="
  value             = "1"
  severity          = "critical"
}

# A rule of your own: something keeps starting sandboxes.
resource "watchfor_alert_rule" "too_many" {
  monitor_id        = watchfor_sandbox_group.agents.monitor_id
  name              = "Too Many Running"
  metric            = "sandbox.running"
  operator          = ">="
  value             = "20"
  severity          = "warning"
  failure_threshold = 2
}
```

The plan of the organization sets how many groups it can have and how many sandboxes are watched at the same time.

## Where the key belongs

The key goes to the backend that starts the sandboxes, as `WATCHFOR_KEY`. The backend signs a token with it for each sandbox, without a call to WatchFor, and gives the sandbox that token as `WATCHFOR_TOKEN`. [Keys and tokens](https://watchfor.io/docs/sandboxes#keys-and-tokens) has the code.

**Do not put the key into a sandbox that runs code you do not trust.** A token works for one sandbox until it expires and can only send that sandbox's numbers. The key can sign a token for any sandbox of the group.

WatchFor shows a key once, so the provider keeps it in the state, marked sensitive. Anyone who can read the state can read it. See [State and secrets](state-and-secrets.md).

To replace a key without a gap:

1. Add a second `watchfor_sandbox_key`, apply, and give the new key to the backend.
2. Wait until the last token that the old key signed has expired. `last_used_at` in `keys` of the [`watchfor_sandbox_group`](../data-sources/sandbox_group.md) data source then stands still.
3. Remove the old resource and apply. That revokes the old key and every token it signed.

## Alert rules

Rules look at the group as a whole, every 15 seconds: many sandboxes with the same trouble are one incident. A new group has four default rules, all of severity `warning`. Take one over with `adopt_system_rule = true` to change it, or to switch it off with `enabled = false`:

| Default rule | `metric` | `operator` | `value` | `failure_threshold` |
| --- | --- | --- | --- | --- |
| Out of Memory | `sandbox.oom` | `>=` | `1` | 1 |
| Disk Almost Full | `sandbox.disk_pct_max` | `>=` | `90` | 2 |
| Forgotten Sandbox | `sandbox.longest_hours` | `>=` | `24` | 1 |
| Can't Reach an Address | `sandbox.unreachable` | `>=` | `1` | 1 |

A rule of your own can use any metric of a group:

| `metric` | What it is |
| --- | --- |
| `sandbox.running` | Sandboxes running now |
| `sandbox.started` | Sandboxes started in the last 10 minutes |
| `sandbox.failed` | Sandboxes whose command after `sandhopper run --` failed, last 10 minutes |
| `sandbox.stopped` | Sandboxes that stopped reporting without a goodbye, last 10 minutes |
| `sandbox.oom` | Sandboxes that ran out of memory, last 10 minutes |
| `sandbox.unreachable` | Sandboxes that cannot reach one of the addresses in their `WATCHFOR_REACH` |
| `sandbox.cpu_pct_max` | CPU use of the busiest sandbox, in percent |
| `sandbox.mem_pct_max` | Highest memory use of a sandbox, in percent |
| `sandbox.disk_pct_max` | Fullest disk of a sandbox, in percent |
| `sandbox.throttled_pct_max` | Longest wait of a sandbox for its CPU limit, in percent of the time |
| `sandbox.longest_hours` | Age of the oldest running sandbox, in hours |
| `sandbox.quiet_minutes` | Minutes since any sandbox reported |

The operators are `>`, `<`, `>=` and `<=`. Set `severity`: a new rule without it is `critical`. A group is not in the monitor type catalog, so a misspelled metric is found by the API during the apply, not in the plan.

## Groups that exist

Import a group by its ID, which is in the address of its page and in the [`watchfor_sandbox_groups`](../data-sources/sandbox_groups.md) data source. Terraform 1.14 and later find the groups themselves, with the list resource [`watchfor_sandbox_group`](../list-resources/sandbox_group.md); see [Adopting existing WatchFor objects](adopting-existing-objects.md).

A key can be imported by `<group_id>/<key_id>`, but WatchFor cannot show it again: `key` is null then. Import a key to be able to revoke it with Terraform; make a new one where the configuration has to pass it on.

The list resource of alert rules does not find the rules of a group. Create them with `adopt_system_rule = true`, or import them by `<group_id>/<rule_id>`.
