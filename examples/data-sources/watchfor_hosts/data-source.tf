# Hosts whose agent has stopped reporting.
data "watchfor_hosts" "offline" {
  status = "offline"
}

output "offline_hosts" {
  value = [for h in data.watchfor_hosts.offline.hosts : h.name]
}

# The monitors of the hosts that are online, for `monitor_ids` of a
# maintenance window that covers all of them.
data "watchfor_hosts" "online" {
  status = "online"
}

output "online_host_monitor_ids" {
  value = [for h in data.watchfor_hosts.online.hosts : h.monitor_id]
}
