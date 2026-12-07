# The monthly report, to two people.
resource "watchfor_report_schedule" "monthly" {
  frequency  = "monthly"
  enabled    = true
  recipients = ["cto@example.com", "ops@example.com"]
}
