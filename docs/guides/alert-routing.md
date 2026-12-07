---
page_title: "Alert routing"
subcategory: ""
description: |-
  From a failed check to a message: how alert rules, monitors, contacts, contact groups and notification channels fit together, with a complete configuration.
---

# Alert routing

A failed check becomes a message in four steps. Each step is one object, and each object is one attribute away from the next:

| Step | Object | Linked by |
| --- | --- | --- |
| 1. A condition holds: the check failed, the answer was slow, a certificate expires soon. | `watchfor_alert_rule` | `monitor_id` |
| 2. An incident opens on the monitor, with the rule's `severity`. | the monitor (`watchfor_http_monitor`, …) | `notification_group_ids` |
| 3. The monitor's contact groups are notified. | `watchfor_contact_group` | `contact_group_ids` of a channel |
| 4. Every enabled channel that delivers for one of these groups, and whose `severity_filter` contains the severity, sends the message. | `watchfor_notification_channel` | |

People are `watchfor_contact` objects, and a group lists its members in `contact_ids`. Members matter to `email` channels, which mail them. Slack, PagerDuty or a webhook deliver to their own address, whoever is in the group.

The contact group is the joint. A monitor does not name channels and a channel does not name monitors: both name groups. To change who hears about a service, change the monitor's groups. To change how a team is reached, change the channels of its group.

Every organization starts with one default contact group and one default channel, an `email` channel that mails the members of that group. A monitor without `notification_group_ids` notifies the default group, and a channel without `contact_group_ids` delivers for it.

## A complete route

```terraform
variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

variable "ntfy_topic" {
  type      = string
  sensitive = true
}

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Who: two people, and the group they are on call in.
resource "watchfor_contact" "maria" {
  name  = "Maria Lopez"
  email = "maria.lopez@example.com"
}

resource "watchfor_contact" "jonas" {
  name  = "Jonas Berg"
  email = "jonas.berg@example.com"
}

resource "watchfor_contact_group" "platform" {
  name        = "Platform team"
  contact_ids = [watchfor_contact.maria.id, watchfor_contact.jonas.id]
}

# How the group is reached. Mail to its members, for every incident.
resource "watchfor_notification_channel" "mail" {
  name              = "Platform mail"
  type              = "email"
  contact_group_ids = [watchfor_contact_group.platform.id]
}

# The team's Slack channel, for every incident.
resource "watchfor_notification_channel" "slack" {
  name              = "Platform alerts"
  type              = "slack"
  contact_group_ids = [watchfor_contact_group.platform.id]

  slack {
    webhook_url_wo         = var.slack_webhook_url
    webhook_url_wo_version = 1
  }
}

# Push notifications to the on-call phone, for critical incidents only.
resource "watchfor_notification_channel" "phone" {
  name              = "On-call phone"
  type              = "ntfy"
  contact_group_ids = [watchfor_contact_group.platform.id]
  severity_filter   = ["critical"]

  ntfy {
    topic = var.ntfy_topic
  }
}

# What is watched, and which group hears about it.
resource "watchfor_http_monitor" "checkout" {
  name                   = "Checkout API"
  target                 = "https://shop.example.com/api/health"
  locations              = data.watchfor_locations.europe.ids
  notification_group_ids = [watchfor_contact_group.platform.id]
}

# When an incident opens. The monitor's own "down" rule is critical and
# reaches all three channels. This rule is a warning: mail and Slack only.
resource "watchfor_alert_rule" "slow" {
  monitor_id      = watchfor_http_monitor.checkout.id
  name            = "Checkout API is slow"
  metric          = "response_time"
  operator        = ">"
  value           = "1500"
  severity        = "warning"
  duration_window = 300
}
```

What this does:

- A check of `Checkout API` fails from enough locations. The monitor's own availability rule opens a **critical** incident. The group `Platform team` is notified: Maria and Jonas get mail, Slack gets a message, and so does the phone.
- The API answers, but slower than 1.5 s for five minutes. The rule `slow` opens a **warning** incident. Mail and Slack get it; the phone does not, because its `severity_filter` is `["critical"]`.
- The incident is resolved. The channels that were told about it are told that it is over.

A group that no channel delivers for notifies nobody: creating the group and naming it on a monitor is not enough. The `mail` channel above is what makes Maria and Jonas receive anything.

To use the organization's default group instead of one of your own, leave out `contact_group_ids` and `notification_group_ids`; the `watchfor_contact_group` data source finds it when you need its ID.

## One more group for one rule

`contact_group_id` of an alert rule adds a group for that rule only: the database team hears about slow queries of a service that otherwise belongs to the platform team. The monitor's groups are still notified.

Setting `notification_group_ids` on a monitor overwrites `contact_group_id` of all its rules. Manage the groups on the monitor, or per rule, not both.

## Test the route

A channel with a mistyped webhook URL looks fine until the first incident. Send a test when the channel is created. On Terraform 1.14 and later the provider has an action for it:

```terraform
variable "ntfy_topic" {
  type      = string
  sensitive = true
}

resource "watchfor_notification_channel" "ops" {
  name = "Ops phone"
  type = "ntfy"

  ntfy {
    topic = var.ntfy_topic
  }
}

# Send one test when the channel is created, and again when its ID changes
# (a channel created anew). A channel that cannot deliver fails this apply,
# not the first real incident.
#
# The test is triggered by a terraform_data resource, not by the channel
# itself: Terraform 1.17 reports a reference cycle on the next change of a
# resource whose own action_trigger runs an action that refers to it.
resource "terraform_data" "test_ops_channel" {
  triggers_replace = [watchfor_notification_channel.ops.id]

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.watchfor_send_test_notification.ops]
    }
  }
}

action "watchfor_send_test_notification" "ops" {
  config {
    channel_id = watchfor_notification_channel.ops.id
    severity   = "warning"
  }
}

# The same action on demand, without changing anything:
#
#   terraform apply -invoke=action.watchfor_send_test_notification.ops
```

The apply fails when the receiving service refuses the message. The test is marked as a test and does not open an incident. See [`watchfor_send_test_notification`](../actions/send_test_notification.md) for its limits.

With OpenTofu, or Terraform before 1.14, use **Send test** on the channel's page in the dashboard, or the API: `POST /notification-channels/{id}/test`.

## Find routes that lead nowhere

A channel that delivers for no group receives nothing, and so does a channel that is switched off. The API warns when such a channel is saved, and the provider passes the warning on. To check the whole organization, including channels that Terraform does not manage:

```terraform
data "watchfor_notification_channels" "all" {}

check "every_channel_is_routed" {
  assert {
    condition = alltrue([
      for c in data.watchfor_notification_channels.all.channels :
      !c.enabled || length(c.contact_group_ids) > 0
    ])
    error_message = "A notification channel is enabled but delivers for no contact group."
  }
}
```

## Things to know

- **Two channels to the same address.** The API refuses a second `webhook` channel with the same `url`, groups and severities, because every incident would be sent twice. Split by severity or by group instead. It cannot see that two Slack or Teams channels use the same webhook URL: those URLs are credentials and stored encrypted.
- **The default channel and the default group** cannot be deleted, and there is always exactly one of each. Which ones they are is set with [`watchfor_default_notification_channel`](../resources/default_notification_channel.md) and [`watchfor_default_contact_group`](../resources/default_contact_group.md).
- **Paging a person.** A channel tells a team. To make one person responsible, with a rotation and steps that escalate, see [On-call](on-call.md).
- **Credentials** of channels are never read back. Use the write-only attributes (`webhook_url_wo`), as above; see [State and secrets](state-and-secrets.md).
- **Severities.** An alert rule is `critical` or `warning`. A channel without `severity_filter` delivers both.
