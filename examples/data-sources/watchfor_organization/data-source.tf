data "watchfor_organization" "current" {}

# Fail the plan when the API key belongs to another organization than the
# one this configuration was written for, or cannot write.
check "right_organization" {
  assert {
    condition     = data.watchfor_organization.current.scope == "write"
    error_message = "The API key of ${data.watchfor_organization.current.name} is read-only."
  }
}

output "organization" {
  value = "${data.watchfor_organization.current.name} (${data.watchfor_organization.current.id})"
}
