# The alert rules of the monitors whose name starts with "shop-", the
# default rules included (they are imported with adopt_system_rule = true).
list "watchfor_alert_rule" "shop" {
  provider = watchfor

  config {
    monitor_name_prefix = "shop-"
  }
}

# Only the rules added to monitors tagged "production", not their defaults.
list "watchfor_alert_rule" "production_custom" {
  provider = watchfor

  config {
    monitor_tag = "production"
    system      = false
  }
}
