resource "watchfor_sandbox_group" "agents" {
  name             = "Coding agents"
  sandbox_provider = "e2b"
}

# The backend that starts the sandboxes signs a token for each one with this
# key.
resource "watchfor_sandbox_key" "backend" {
  group_id = watchfor_sandbox_group.agents.id
  name     = "Production backend"
}

output "watchfor_key" {
  value     = watchfor_sandbox_key.backend.key
  sensitive = true
}

# A default rule, taken over: critical instead of a warning.
resource "watchfor_alert_rule" "out_of_memory" {
  monitor_id        = watchfor_sandbox_group.agents.monitor_id
  adopt_system_rule = true
  name              = "Out of Memory"
  metric            = "sandbox.oom"
  operator          = ">="
  value             = "1"
  severity          = "critical"
}

# A rule of your own: something keeps starting sandboxes.
resource "watchfor_alert_rule" "too_many" {
  monitor_id        = watchfor_sandbox_group.agents.monitor_id
  name              = "Too Many Running"
  metric            = "sandbox.running"
  operator          = ">="
  value             = "20"
  severity          = "warning"
  failure_threshold = 2
}
