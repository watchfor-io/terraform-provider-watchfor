---
page_title: "On-call"
subcategory: ""
description: |-
  Page a person, not a channel: members, on-call schedules, escalation policies and the contact group that starts them, with a complete configuration.
---

# On-call

A notification channel tells a team that something is wrong. On-call makes one person responsible for it: WatchFor pages whoever is on call, waits for an acknowledgement, and moves on to the next step when none comes.

Five objects make the chain. Each refers to the one before it:

| | Object | What it says | Refers to |
| --- | --- | --- | --- |
| 1 | member (`watchfor_member`, read-only) | A person with an account. | |
| 2 | `watchfor_on_call_schedule` | Who is on call when. | members, in `participant_ids` |
| 3 | `watchfor_escalation_policy` | Who is paged, in which order, and how long each step waits. | schedules, members, channels, in `target` blocks |
| 4 | `watchfor_contact_group` | Whose incidents start the policy. | the policy, in `escalation_policy_id` |
| 5 | `watchfor_http_monitor`, … (one resource per monitor type) | What is watched. | the group, in `notification_group_ids` |

The contact group is the joint here too, as it is for [alert routing](alert-routing.md): a monitor names groups, never a policy. An incident of the monitor notifies the group's channels and starts the group's policy.

The plan limits the number of schedules: `limits.max_on_call_schedules` and `usage.on_call_schedules` of the [`watchfor_plan`](../data-sources/plan.md) data source say how many the organization may have and has.

## A complete configuration

```terraform
variable "on_call_emails" {
  type        = list(string)
  description = "Email addresses of the people who take turns, in rotation order. Each has an account in the organization."
}

variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# 1. The people. On-call works with members of the organization (people
#    with an account), looked up by email.
data "watchfor_member" "on_call" {
  count = length(var.on_call_emails)
  email = var.on_call_emails[count.index]
}

# 2. Who is on call when: a week each, handing over on Monday at 09:00.
resource "watchfor_on_call_schedule" "platform" {
  name     = "Platform"
  timezone = "Europe/Vilnius"

  layer {
    rotation        = "weekly"
    handoff_time    = "09:00"
    anchor_date     = "2026-01-05"
    participant_ids = data.watchfor_member.on_call[*].id
  }
}

# 3. Who is paged, and in which order.
resource "watchfor_escalation_policy" "platform" {
  name         = "Platform incidents"
  repeat_count = 2

  # At once: whoever is on call.
  step {
    wait_minutes = 0

    target {
      schedule_id = watchfor_on_call_schedule.platform.id
    }
  }

  # No acknowledgement after 15 minutes: the first person of the list as
  # well, whoever is on call.
  step {
    wait_minutes = 15

    target {
      member_id = data.watchfor_member.on_call[0].id
    }
  }
}

# 4. The contact group ties it together: its incidents start the policy.
resource "watchfor_contact_group" "platform" {
  name                 = "Platform team"
  escalation_policy_id = watchfor_escalation_policy.platform.id
}

# 5. The group's channel. Paging reaches one person; the channel tells the
#    team.
resource "watchfor_notification_channel" "slack" {
  name              = "Platform incidents"
  type              = "slack"
  contact_group_ids = [watchfor_contact_group.platform.id]

  slack {
    webhook_url_wo         = var.slack_webhook_url
    webhook_url_wo_version = 1
  }
}

# 6. What is watched, and which group hears about it.
resource "watchfor_http_monitor" "checkout" {
  name                   = "Checkout API"
  target                 = "https://shop.example.com/api/health"
  locations              = data.watchfor_locations.europe.ids
  notification_group_ids = [watchfor_contact_group.platform.id]
}

# Who would be paged right now.
data "watchfor_on_call_schedule" "platform" {
  id = watchfor_on_call_schedule.platform.id
}

output "on_call_now" {
  value = try(data.watchfor_on_call_schedule.platform.on_call.email, null)
}
```

What this does when `Checkout API` goes down:

1. The monitor's availability rule opens a critical incident and notifies the group `Platform team`.
2. The group's Slack channel gets the message.
3. The group's escalation policy starts. Step one pages whoever is on call on `Platform` at that moment.
4. Fifteen minutes later, when nobody has acknowledged the incident, step two pages the first person of the list as well.
5. Still no acknowledgement: the two steps run again, twice (`repeat_count = 2`). Acknowledging or resolving the incident stops the policy.

## Members

On-call pages people, and people are **members**: they have an account in the organization, and they choose themselves how they are paged (the app, a phone number). Members are invited and removed in the dashboard; the provider reads them, by email address.

A member is not a contact. A [`watchfor_contact`](../resources/contact.md) is an address that an `email` channel mails; it needs no account and cannot be paged.

A member who has no way to be paged is on call in name only. `reachable` says so, and a `check` block makes it visible in every plan:

```terraform
check "everyone_on_call_can_be_paged" {
  assert {
    condition     = alltrue(data.watchfor_member.on_call[*].reachable)
    error_message = "Someone in the rotation has no on-call contact method and no device with on-call pages on."
  }
}
```

The API also warns when a schedule is saved with such a participant, and the provider passes the warning on.

## Schedules

- **The order of `participant_ids` is the rotation.** Reordering the list changes who is on call.
- **`anchor_date` fixes the rotation.** The first participant starts on that date at `handoff_time`; every later shift follows from it. Keep it when you add someone, unless you want the turns to shift.
- **Layers stack.** Where two `layer` blocks cover the same time, the later block wins. A second layer with a `restrictions` block is how nights or weekends get a rotation of their own.
- **`timezone` is an exact IANA name.** `Europe/Vilnius`, not `europe/vilnius` and not `+02:00`. The provider checks the name at plan time and suggests the right one.
- **Switching off and deleting** a schedule that a policy still pages is refused by the API, because those steps would then page nobody. In one configuration Terraform orders the changes by itself. For a policy that lives elsewhere, `force_disable` and `force_destroy` say that it is intended.

## Escalation policies

- **Steps run in the order of the `step` blocks.** `wait_minutes` of the first step counts from the incident, of every other step from the step before it.
- **A step pages all its targets at once.** A target is a schedule (whoever is on call), a member, or a notification channel.
- **A policy does nothing until a contact group names it.** The API says so when a policy is created; in a configuration like the one above the group follows in the same apply, and the provider does not repeat that warning.
- **A deleted target is drift.** When a schedule, member or channel that a step pages disappears, the step stays and pages nobody. The next plan shows the target as missing.

## Overrides

Someone swapping a shift this afternoon does that in the dashboard or the app. [`watchfor_on_call_override`](../resources/on_call_override.md) is for cover that is known in advance and should be reviewed like the rest of the configuration: planned leave, a public holiday, a release weekend.

An override that has ended stays in the state unchanged and never shows a difference; remove its block when convenient.

## Who is on call now

The [`watchfor_on_call_schedule`](../data-sources/on_call_schedule.md) data source has `on_call` (the person, and until when) and `upcoming_shifts`, as in the output at the end of the configuration above. Both are what the API says at the moment of the plan: they change as time passes, so do not build resources from them.

## Import

| Resource | Import ID |
| --- | --- |
| `watchfor_on_call_schedule` | `<schedule_id>`, a whole number |
| `watchfor_escalation_policy` | `<policy_id>`, a whole number |
| `watchfor_on_call_override` | `<schedule_id>/<override_id>`; only an override that is running or still ahead |

`terraform plan -generate-config-out` writes the layers and steps as blocks. Member IDs come out as literal UUIDs; replace them with `watchfor_member` lookups when you want the configuration to name people by email.
