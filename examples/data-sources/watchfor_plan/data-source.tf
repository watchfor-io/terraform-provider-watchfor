data "watchfor_plan" "current" {}

locals {
  limits = data.watchfor_plan.current.limits
  usage  = data.watchfor_plan.current.usage
}

# Stop the plan, before anything is created, when the organization's plan
# does not include what this configuration needs. 0 means "not included".
resource "watchfor_host" "cache1" {
  name = "cache1.example.com"

  lifecycle {
    precondition {
      condition     = local.limits.max_hosts != 0
      error_message = "The ${data.watchfor_plan.current.name} plan does not include hosts."
    }
  }
}

# Warn when the monitors are about to run out. -1 means unlimited, so a
# comparison has to allow for it.
check "monitor_slots" {
  assert {
    condition     = local.limits.max_monitors == -1 || local.limits.max_monitors - local.usage.monitors >= 5
    error_message = "Fewer than 5 of the ${local.limits.max_monitors} monitors of the ${data.watchfor_plan.current.name} plan are free."
  }
}

output "plan" {
  value = data.watchfor_plan.current.name
}
