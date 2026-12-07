resource "watchfor_host" "db1" {
  name        = "db1.example.com"
  description = "Primary database server."

  # Changing a value here issues a new token and keeps the host.
  rotation_triggers = {
    version = "1"
  }
}

# The token is what the agent on the server authenticates with. It is
# sensitive and stored in the state; hand it to the server's provisioning or
# to a secret store.
output "db1_agent_token" {
  value     = watchfor_host.db1.token
  sensitive = true
}

# The host's monitor is what a maintenance window covers.
resource "watchfor_maintenance_window" "db1_kernel_update" {
  name             = "db1 kernel update"
  starts_at        = "2030-04-07T01:00:00Z"
  duration_minutes = 45
  monitor_ids      = [watchfor_host.db1.monitor_id]
}
