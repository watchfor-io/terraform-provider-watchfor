# Every monitor type the API has.
data "watchfor_monitor_types" "all" {}

output "monitor_types" {
  value = data.watchfor_monitor_types.all.ids
}

# One type: the metrics an alert rule of an http monitor can watch, and
# where each config key of the API is set in this provider.
data "watchfor_monitor_types" "http" {
  type = "http"
}

output "http_alert_metrics" {
  value = [for m in data.watchfor_monitor_types.http.types[0].alert_metrics : m.metric]
}

output "http_arguments" {
  value = { for k in data.watchfor_monitor_types.http.types[0].config_keys : k.key => k.argument }
}
