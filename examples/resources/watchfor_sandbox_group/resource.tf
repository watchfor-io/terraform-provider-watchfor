resource "watchfor_sandbox_group" "agents" {
  name             = "Coding agents"
  sandbox_provider = "e2b"
}

# The backend that starts the sandboxes needs a key of the group.
resource "watchfor_sandbox_key" "backend" {
  group_id = watchfor_sandbox_group.agents.id
  name     = "Production backend"
}

# The default rule "Forgotten Sandbox", taken over: nothing here should run
# for more than two hours.
resource "watchfor_alert_rule" "forgotten" {
  monitor_id        = watchfor_sandbox_group.agents.monitor_id
  adopt_system_rule = true
  name              = "Forgotten Sandbox"
  metric            = "sandbox.longest_hours"
  operator          = ">="
  value             = "2"
  severity          = "warning"
}
