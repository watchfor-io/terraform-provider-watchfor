variable "on_call_emails" {
  type = list(string)
}

data "watchfor_member" "lead" {
  email = var.on_call_emails[0]
}

resource "watchfor_escalation_policy" "critical" {
  name = "Critical"

  step {
    wait_minutes = 0

    target {
      member_id = data.watchfor_member.lead.id
    }
  }
}

data "watchfor_escalation_policy" "critical" {
  id = watchfor_escalation_policy.critical.id
}

# Steps whose targets no longer exist page nobody.
output "dead_targets" {
  value = flatten([
    for i, step in data.watchfor_escalation_policy.critical.steps :
    [for t in step.targets : "step ${i + 1}" if !t.exists]
  ])
}
