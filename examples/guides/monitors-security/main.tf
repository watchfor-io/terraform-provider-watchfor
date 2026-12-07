data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The TLS certificate: validity, expiry, and reminders while an expiry
# incident stays open.
resource "watchfor_ssl_monitor" "certificate" {
  name      = "Certificate"
  target    = "example.com"
  interval  = 3600
  locations = data.watchfor_locations.europe.ids

  settings {
    port                 = 443
    expiry_reminder_days = [14, 7, 1]
  }
}

# Open an incident 30 days before the certificate expires instead of the
# default 14, by taking over the type's default rule.
resource "watchfor_alert_rule" "certificate_expiry" {
  monitor_id        = watchfor_ssl_monitor.certificate.id
  adopt_system_rule = true
  name              = "Certificate expires soon"
  metric            = "ssl.days_until_expiry"
  operator          = "<"
  value             = "30"
  severity          = "warning"
}

# The domain registration.
resource "watchfor_rdap_monitor" "domain" {
  name      = "Domain registration"
  target    = "example.com"
  interval  = 86400
  locations = data.watchfor_locations.europe.ids

  settings {
    expiry_reminder_days = [30, 7]
  }
}

# SPF, DKIM and DMARC records of the sending domain.
resource "watchfor_email_policy_monitor" "email_authentication" {
  name      = "Email authentication records"
  target    = "example.com"
  interval  = 3600
  locations = data.watchfor_locations.europe.ids

  settings {
    check_spf   = true
    check_dmarc = true
    check_dkim  = false
  }
}

# Google Safe Browsing. WatchFor chooses the locations of this type itself.
resource "watchfor_safe_browsing_monitor" "safe_browsing" {
  name   = "Safe Browsing status"
  target = "https://example.com"
}
