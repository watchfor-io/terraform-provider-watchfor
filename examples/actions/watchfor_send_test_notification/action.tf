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
