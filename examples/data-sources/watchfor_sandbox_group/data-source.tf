resource "watchfor_sandbox_group" "agents" {
  name = "Coding agents"
}

# The group with its working keys, and what its sandboxes report.
data "watchfor_sandbox_group" "agents" {
  id = watchfor_sandbox_group.agents.id
}

# When each key was last used: a key can be revoked once this stands still.
output "keys_last_used" {
  value = { for k in data.watchfor_sandbox_group.agents.keys : k.id => "${k.name}: ${coalesce(k.last_used_at, "never")}" }
}

# A group that is managed somewhere else is looked up by its exact name:
#
#   data "watchfor_sandbox_group" "batch_jobs" {
#     name = "Batch jobs"
#   }
#
# and referenced, for example, as the group of a key:
#
#   group_id = data.watchfor_sandbox_group.batch_jobs.id
