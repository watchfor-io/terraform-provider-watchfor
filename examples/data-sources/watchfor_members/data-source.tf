data "watchfor_members" "all" {}

# Who could not be paged right now.
output "unreachable_members" {
  value = [for m in data.watchfor_members.all.members : m.email if !m.reachable]
}

data "watchfor_members" "admins" {
  role = "admin"
}
