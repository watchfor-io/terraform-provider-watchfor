variable "on_call_emails" {
  type = list(string)
}

# One member by email. Letter case does not matter.
data "watchfor_member" "lead" {
  email = var.on_call_emails[0]
}

# Several, in the order of the list: the order of a rotation.
data "watchfor_member" "on_call" {
  count = length(var.on_call_emails)
  email = var.on_call_emails[count.index]
}

output "on_call_ids" {
  value = data.watchfor_member.on_call[*].id
}

# A member who cannot be paged is on call in name only.
check "the_lead_can_be_paged" {
  assert {
    condition     = data.watchfor_member.lead.reachable
    error_message = "The team lead has no on-call contact method and no device with on-call pages on."
  }
}
