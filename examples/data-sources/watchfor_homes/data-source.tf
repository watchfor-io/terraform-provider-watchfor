data "watchfor_homes" "all" {}

# Which version of the WatchFor integration each home runs.
output "integration_versions" {
  value = { for h in data.watchfor_homes.all.homes : h.id => "${h.name}: ${coalesce(h.integration_version, "unknown")}" }
}
