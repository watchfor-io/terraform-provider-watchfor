data "watchfor_sandbox_groups" "all" {}

# Groups with an open incident.
output "groups_with_incidents" {
  value = [for g in data.watchfor_sandbox_groups.all.groups : g.name if length(g.open_incidents) > 0]
}

# Groups that more sandboxes wanted to report to than the plan allows.
output "groups_over_the_limit" {
  value = [for g in data.watchfor_sandbox_groups.all.groups : g.name if g.turned_away > 0]
}
