# One object of every type a list resource finds. Used by TestAdoptExisting:
# created here, then found by the list resource examples (`terraform query`)
# or imported by identity in a second working directory that knows nothing
# but the name prefix, and planned there: nothing but imports.

variable "name_prefix" {
  type = string
}

variable "member_ids" {
  type = list(string)
}

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

resource "watchfor_http_monitor" "site" {
  name      = "${var.name_prefix}site"
  target    = "https://example.com"
  paused    = true
  tags      = ["adopt"]
  locations = [sort(data.watchfor_locations.europe.ids)[0]]
}

resource "watchfor_alert_rule" "slow" {
  monitor_id = watchfor_http_monitor.site.id
  name       = "Slow"
  metric     = "response_time"
  operator   = ">"
  value      = "4000"
  severity   = "warning"
}

resource "watchfor_contact" "oncall" {
  name  = "${var.name_prefix}oncall"
  email = "delivered+${var.name_prefix}oncall@resend.dev"
}

resource "watchfor_contact_group" "team" {
  name        = "${var.name_prefix}team"
  contact_ids = [watchfor_contact.oncall.id]
}

resource "watchfor_notification_channel" "pager" {
  name              = "${var.name_prefix}pager"
  type              = "ntfy"
  enabled           = false
  contact_group_ids = [watchfor_contact_group.team.id]

  ntfy {
    topic = "${var.name_prefix}pager"
  }
}

resource "watchfor_maintenance_window" "upgrade" {
  name             = "${var.name_prefix}upgrade"
  starts_at        = "2030-03-02T22:00:00Z"
  duration_minutes = 90
  monitor_ids      = [watchfor_http_monitor.site.id]
}

resource "watchfor_sandbox_group" "agents" {
  name             = "${var.name_prefix}agents"
  sandbox_provider = "docker"
  paused           = true
}

resource "watchfor_status_page" "public" {
  name = "${var.name_prefix}status"
  slug = lower(replace("${var.name_prefix}status", "_", "-"))
}

resource "watchfor_on_call_schedule" "primary" {
  name     = "${var.name_prefix}primary"
  timezone = "Europe/Vilnius"

  layer {
    rotation        = "weekly"
    handoff_time    = "09:00"
    anchor_date     = "2026-01-05"
    participant_ids = var.member_ids
  }
}

resource "watchfor_escalation_policy" "critical" {
  name = "${var.name_prefix}critical"

  step {
    wait_minutes = 0

    target {
      schedule_id = watchfor_on_call_schedule.primary.id
    }
  }
}

output "ids" {
  value = {
    monitor            = watchfor_http_monitor.site.id
    alert_rule         = watchfor_alert_rule.slow.id
    contact            = watchfor_contact.oncall.id
    contact_group      = watchfor_contact_group.team.id
    channel            = tostring(watchfor_notification_channel.pager.id)
    maintenance_window = watchfor_maintenance_window.upgrade.id
    sandbox_group      = watchfor_sandbox_group.agents.id
    status_page        = watchfor_status_page.public.id
    schedule           = tostring(watchfor_on_call_schedule.primary.id)
    policy             = tostring(watchfor_escalation_policy.critical.id)
  }
}
