data "watchfor_contact_groups" "all" {}

locals {
  # Name → ID, to refer to a group by its name:
  # local.contact_group_ids["Platform on-call"]
  contact_group_ids = { for g in data.watchfor_contact_groups.all.groups : g.name => g.id }
}

# The default group, without a second data source.
output "default_contact_group_id" {
  value = one([for g in data.watchfor_contact_groups.all.groups : g.id if g.is_default])
}
