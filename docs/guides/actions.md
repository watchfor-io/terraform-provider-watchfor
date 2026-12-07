---
page_title: "Actions: checks, pauses and maintenance on demand"
subcategory: ""
description: |-
  When to use an action instead of a resource attribute: run a check now, pause and resume monitors for a procedure, end a maintenance window early, test a channel.
---

# Actions: checks, pauses and maintenance on demand

A resource describes how something **is**: a monitor that exists with these settings, a window that mutes alerts on Saturday night. An action **does** something once: check this monitor now, end that window, pause these monitors for the next twenty minutes. Actions run when a resource is created or changed (`action_trigger` in its `lifecycle`), or on demand:

```shell
terraform apply -invoke=action.watchfor_check_now.shop
```

An action changes nothing in the state and leaves no difference in the next plan.

| Action | What it does |
| --- | --- |
| [`watchfor_check_now`](../actions/check_now.md) | Runs one check of each monitor now. With `wait_for_result`, fails when a probe cannot reach its target. |
| [`watchfor_pause_monitors`](../actions/pause_monitors.md) | Pauses monitors chosen by ID or tag; their open incidents close. |
| [`watchfor_resume_monitors`](../actions/resume_monitors.md) | Resumes them; each gets an immediate check. |
| [`watchfor_complete_maintenance_window`](../actions/complete_maintenance_window.md) | Ends a running maintenance window now instead of at its planned end. |
| [`watchfor_send_test_notification`](../actions/send_test_notification.md) | Sends a test through a notification channel; fails when it is not delivered. |

Actions need **Terraform 1.14 or later**. OpenTofu (1.13 and earlier) and older Terraform versions load the provider and work with every resource and data source; they reject a configuration that contains an `action` block.

## Action or attribute?

| You want | Use |
| --- | --- |
| A monitor that stays paused until the configuration says otherwise | `paused = true` on the monitor resource ([`watchfor_http_monitor`](../resources/http_monitor.md), …) |
| Monitors paused during a migration, a failover test or a deliberate outage, and resumed when it is over | `watchfor_pause_monitors` and `watchfor_resume_monitors`, with `paused` **left out** of those monitors' configuration |
| Planned work during which checks keep running, alerts are muted and the time is left out of the uptime figures | [`watchfor_maintenance_window`](../resources/maintenance_window.md) |
| The window to end when the work is done, not at its planned end | `watchfor_complete_maintenance_window` |
| A result right after creating or changing a monitor, or a smoke test after a deployment | `watchfor_check_now` |
| Proof that a new channel delivers | `watchfor_send_test_notification` on `after_create` |

The rule behind the table: what should be true until someone changes the configuration belongs in a resource; what happens once, at a moment the configuration cannot know, is an action.

**A monitor whose configuration sets `paused`** is put back to that value by the next apply: the pause actions and the attribute work against each other. Leave the attribute out of monitors the actions pause and resume. The resource then keeps whatever state the monitor is in, and a paused monitor is not a difference.

## A deployment pipeline

```shell
# Before: mute the shop's alerts for the deployment.
terraform apply -target=watchfor_maintenance_window.deploy -var deploy_started_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)

./deploy.sh

# After: end the window, then check every monitor of the shop at once.
terraform apply -invoke=action.watchfor_complete_maintenance_window.deploy
terraform apply -invoke=action.watchfor_check_now.shop
```

```terraform
variable "deploy_started_at" {
  type        = string
  description = "When the deployment starts (RFC 3339), set by the pipeline."
  default     = "2030-06-01T09:00:00Z"
}

resource "watchfor_maintenance_window" "deploy" {
  name             = "Deployment"
  starts_at        = var.deploy_started_at
  duration_minutes = 60
  monitor_tags     = ["shop"]
}

# The deployment usually takes ten minutes, not the sixty the window is
# planned for. When it is done, the pipeline ends the window, so that alerts
# resume and the rest of the hour counts towards uptime again:
#
#   terraform apply -invoke=action.watchfor_complete_maintenance_window.deploy
#
# A window that is not running (not started yet, or already over) is left as
# it is, with a warning.
action "watchfor_complete_maintenance_window" "deploy" {
  config {
    maintenance_window_id = watchfor_maintenance_window.deploy.id
  }
}
```

## Things to know

- **Budgets.** The plan allows a number of immediate checks per monitor per hour, shared with the dashboard; `watchfor_check_now` fails with the time of the next allowed check when the budget is used up. A test notification is limited to one per channel per minute. Triggering on `after_create` (and `after_update` where it is wanted) stays well inside both; triggering on every apply does not.
- **Selection by tag** is resolved when the action runs. A tag that no monitor has is an error, so that a mistyped tag does not silently do nothing.
- **An action that refers to the resource whose `action_trigger` runs it** works on Terraform 1.14, but Terraform 1.17 reports `action reference cycle` on the next plan that changes that resource (and warns already on create). Three ways that work: select monitors by `tag`, which refers to nothing; trigger the action from a `terraform_data` resource whose `triggers_replace` lists what should run it again, as in the examples; or, on Terraform 1.17, refer to the triggering resource as `caller` (`monitor_ids = [caller.id]`), which Terraform 1.14 does not know.
- **Failures.** An action that fails fails the apply, after the resource change that triggered it has been saved. Nothing is rolled back.
