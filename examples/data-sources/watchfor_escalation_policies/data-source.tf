data "watchfor_escalation_policies" "all" {}

# Policies that no contact group starts do nothing.
output "unused_policies" {
  value = [for p in data.watchfor_escalation_policies.all.policies : p.name if length(p.contact_group_ids) == 0]
}
