# adopt.tfquery.hcl: everything of the "shop" team, found by name prefix.
# `terraform query -generate-config-out=shop.tf` writes a resource block and
# an import block for each object found.

# Monitors are listed per type: one block for each type the team uses (the
# `watchfor_monitors` data source says which types exist).
list "watchfor_http_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_api_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_alert_rule" "shop" {
  provider = watchfor

  config {
    monitor_name_prefix = "shop-"
  }
}

list "watchfor_contact" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_contact_group" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_notification_channel" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_maintenance_window" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_sandbox_group" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_status_page" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_on_call_schedule" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

list "watchfor_escalation_policy" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}
