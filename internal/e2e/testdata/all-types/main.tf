# One monitor of every type the catalog has, with settings that exercise
# every kind of attribute (strings, numbers, booleans, enums, sets, lists
# and maps of objects, secrets, a write-only header value). The end-to-end test applies this, expects
# an empty plan, then imports every monitor with a generated configuration
# and expects an empty plan again.
#
# Monitors of targets that are not ours are paused: they exist and can be
# configured, and no check ever runs.

variable "name_prefix" {
  type        = string
  description = "Starts the name of every monitor, so that leftovers can be swept."
}

variable "map_of_objects" {
  type        = bool
  default     = true
  description = "Set seo.expect, a map of objects keyed by URL. The test turns it off for OpenTofu, whose config generation fails on such a map."
}

variable "secret" {
  type        = string
  sensitive   = true
  default     = "tf-acc-not-a-real-secret"
  description = "Stands in for every credential."
}

data "watchfor_locations" "monitoring" {
  browser = false
  region  = "Europe"
}

data "watchfor_locations" "browser" {
  browser    = true
  capability = "playwright"
}

locals {
  locations = [data.watchfor_locations.monitoring.ids[0]]
  browsers  = [data.watchfor_locations.browser.ids[0]]
}

resource "watchfor_api_monitor" "api" {
  name      = "${var.name_prefix}api"
  target    = "https://watchfor.io/api/v1/meta/monitor-types"
  locations = local.locations
  paused    = true

  settings {
    method           = "POST"
    follow_redirects = false
    auth_type        = "bearer"
    bearer_token     = var.secret
    request_body     = jsonencode({ ping = true })
    transport_mode   = "tcp"
    timeout_seconds  = 20
    ip_version       = "ip4"
    request_headers = [
      { key = "Content-Type", value = "application/json" },
      { key = "X-API-Key", value_wo = var.secret, value_wo_version = 1 },
    ]
    assertions = [
      { source = "status_code", operator = "eq", value = "200" },
      { source = "json_body", property = "$.object", operator = "eq", value = "list" },
      { source = "header", property = "content-type", operator = "exists" },
    ]
    extractions = [
      { name = "has_more", path = "$.has_more" },
    ]
    expiry_reminder_days = [14, 3]
  }
}

resource "watchfor_blacklist_monitor" "blacklist" {
  name      = "${var.name_prefix}blacklist"
  target    = "watchfor.io"
  interval  = 3600
  locations = local.locations
  paused    = true

  settings {
    rbls_text       = "bl.spamcop.net\nb.barracudacentral.org"
    timeout_seconds = 30
  }
}

resource "watchfor_breach_monitor" "breach" {
  name      = "${var.name_prefix}breach"
  target    = "watchfor.io"
  interval  = 21600
  locations = local.locations
  paused    = true
}

resource "watchfor_brotli_monitor" "brotli" {
  name      = "${var.name_prefix}brotli"
  target    = "https://watchfor.io"
  interval  = 1800
  locations = local.locations
  paused    = true

  settings {
    timeout_seconds = 15
    ip_version      = "any"
  }
}

resource "watchfor_browser_monitor" "browser" {
  name      = "${var.name_prefix}browser"
  target    = "https://watchfor.io"
  interval  = 3600
  locations = local.browsers
  paused    = true

  settings {
    preset          = "mobile"
    timeout_seconds = 60
  }
}

resource "watchfor_cdn_monitor" "cdn" {
  name      = "${var.name_prefix}cdn"
  target    = "https://watchfor.io"
  interval  = 600
  locations = local.locations
  paused    = true

  settings {
    expected_provider = "cloudflare"
    track_cache       = true
  }
}

resource "watchfor_cms_monitor" "cms" {
  name      = "${var.name_prefix}cms"
  target    = "https://wordpress.org"
  interval  = 1800
  locations = local.locations
  paused    = true

  settings {
    expected_cms = "WordPress"
  }
}

resource "watchfor_dns_monitor" "dns" {
  name      = "${var.name_prefix}dns"
  target    = "watchfor.io"
  locations = local.locations
  paused    = true

  settings {
    query_type      = "A"
    resolver        = "1.1.1.1"
    capture_records = true
    expected_values = ["192.0.2.10", "192.0.2.11"]
    match_mode      = "any_exact"
    timeout_seconds = 5
  }
}

resource "watchfor_email_policy_monitor" "email_policy" {
  name      = "${var.name_prefix}email-policy"
  target    = "watchfor.io"
  interval  = 3600
  locations = local.locations
  paused    = true

  settings {
    check_spf      = true
    check_dmarc    = true
    check_dkim     = true
    dkim_selectors = "google, selector1"
  }
}

resource "watchfor_email_roundtrip_monitor" "email_roundtrip" {
  name      = "${var.name_prefix}email-roundtrip"
  target    = "smtp.example.com"
  interval  = 600
  locations = local.locations
  paused    = true

  settings {
    smtp_port                = 587
    smtp_tls_mode            = "starttls"
    smtp_username            = "probe@example.com"
    smtp_password            = var.secret
    from_address             = "probe@example.com"
    to_address               = "probe@example.com"
    receive_protocol         = "imap"
    receive_host             = "imap.example.com"
    receive_port             = 993
    receive_tls_mode         = "implicit"
    receive_same_credentials = true
    mailbox                  = "INBOX"
    check_spam_folder        = true
    delivery_timeout_seconds = 120
    delete_after             = true
  }
}

resource "watchfor_favicon_monitor" "favicon" {
  name      = "${var.name_prefix}favicon"
  target    = "https://watchfor.io"
  interval  = 1800
  locations = local.locations
  paused    = true
}

resource "watchfor_ftp_monitor" "ftp" {
  name      = "${var.name_prefix}ftp"
  target    = "ftp.example.com"
  locations = local.locations
  paused    = true

  settings {
    port       = 21
    username   = "probe"
    password   = var.secret
    secure     = true
    check_list = true
    list_limit = 50
  }
}

resource "watchfor_game_monitor" "game" {
  name      = "${var.name_prefix}game"
  target    = "play.example.com:27015"
  locations = local.locations
  paused    = true

  settings {
    preset       = "cs2"
    players      = true
    packet_loss  = true
    packet_count = 5
  }
}

resource "watchfor_grpc_monitor" "grpc" {
  name      = "${var.name_prefix}grpc"
  target    = "grpc.example.com:443"
  locations = local.locations
  paused    = true

  settings {
    mode            = "call"
    tls             = true
    method          = "acme.inventory.v1.Inventory/GetItem"
    request_json    = jsonencode({ id = "probe" })
    accept_codes    = ["OK", "NOT_FOUND"]
    timeout_seconds = 5
    metadata = [
      { key = "x-tenant", value = "acme" },
      { key = "authorization", value = "Bearer ${var.secret}", secret = true },
    ]
    assertions = [
      { path = "$.id", op = "eq", value = "probe" },
    ]
  }
}

resource "watchfor_heartbeat_monitor" "heartbeat" {
  name = "${var.name_prefix}heartbeat"

  settings {
    schedule_mode   = "cron"
    cron_expression = "0 3 * * *"
    timezone        = "Europe/Vilnius"
    grace_seconds   = 900
  }
}

resource "watchfor_http_monitor" "http" {
  name                    = "${var.name_prefix}http"
  target                  = "https://watchfor.io"
  interval                = 300
  locations               = local.locations
  scheduling_strategy     = "random"
  tags                    = ["tf-acc", "team:web"]
  description             = "Public website"
  confirmation_threshold  = 2
  duration_window         = 60
  repeat_interval_seconds = 3600

  settings {
    method                   = "GET"
    follow_redirects         = true
    auth_type                = "basic"
    auth_username            = "probe"
    auth_password            = var.secret
    transport_mode           = "auto"
    timeout_seconds          = 10
    keyword_value            = "WatchFor"
    keyword_mode             = "contains"
    keyword_pattern_type     = "text"
    keyword_case_insensitive = true
    ip_version               = "any"
    expiry_reminder_days     = [30, 7]
    accepted_status_codes    = ["2xx", "301"]
    request_headers = [
      { key = "Accept", value = "text/html" },
    ]
  }
}

resource "watchfor_icmp_monitor" "icmp" {
  name      = "${var.name_prefix}icmp"
  target    = "watchfor.io"
  locations = local.locations
  paused    = true

  settings {
    count       = 3
    packet_size = 64
  }
}

resource "watchfor_imap_monitor" "imap" {
  name      = "${var.name_prefix}imap"
  target    = "imap.example.com"
  locations = local.locations
  paused    = true

  settings {
    port             = 993
    tls_mode         = "implicit"
    verify_tls       = true
    username         = "probe@example.com"
    password         = var.secret
    mailbox          = "INBOX"
    list_folders     = true
    check_newest_age = true
  }
}

resource "watchfor_integrity_monitor" "integrity" {
  name      = "${var.name_prefix}integrity"
  target    = "https://watchfor.io"
  interval  = 900
  locations = local.locations
  paused    = true

  settings {
    pages                   = ["https://watchfor.io/", "https://watchfor.io/pricing"]
    text_change_threshold   = 25
    page_thresholds         = { "https://watchfor.io/pricing" = 10 }
    ignore_selectors        = [".cookie-banner", "#clock"]
    check_headers           = true
    check_script_content    = true
    trusted_origins         = ["https://challenges.cloudflare.com"]
    keywords                = ["casino"]
    auto_accept_after_hours = 24
    auto_accept_security    = false
  }
}

resource "watchfor_mcp_monitor" "mcp" {
  name      = "${var.name_prefix}mcp"
  target    = "https://mcp.example.com/mcp"
  locations = local.locations
  paused    = true

  settings {
    bearer_token    = var.secret
    track_inventory = true
    timeout_seconds = 20
    request_headers = [
      { key = "X-Client", value = "watchfor" },
    ]
  }
}

resource "watchfor_mtr_monitor" "mtr" {
  name      = "${var.name_prefix}mtr"
  target    = "watchfor.io"
  interval  = 300
  locations = local.locations
  paused    = true

  settings {
    protocol = "icmp"
    count    = 5
    max_hops = 30
  }
}

resource "watchfor_ntp_monitor" "ntp" {
  name      = "${var.name_prefix}ntp"
  target    = "pool.ntp.org"
  locations = local.locations
  paused    = true

  settings {
    count             = 3
    max_abs_offset_ms = 500
    require_synced    = true
  }
}

resource "watchfor_playwright_monitor" "playwright" {
  name      = "${var.name_prefix}playwright"
  target    = "https://watchfor.io"
  interval  = 900
  locations = local.browsers
  paused    = true

  settings {
    script          = <<-EOT
      import { test, expect } from "@playwright/test";

      test("home page loads", async ({ page }) => {
        await page.goto("https://watchfor.io");
        await expect(page).toHaveTitle(/WatchFor/);
      });
    EOT
    timeout_seconds = 60
    retry           = true
    trace           = false
  }
}

resource "watchfor_pop3_monitor" "pop3" {
  name      = "${var.name_prefix}pop3"
  target    = "pop.example.com"
  locations = local.locations
  paused    = true

  settings {
    port     = 995
    tls_mode = "implicit"
    username = "probe@example.com"
    password = var.secret
  }
}

resource "watchfor_ports_monitor" "ports" {
  name   = "${var.name_prefix}ports"
  target = "watchfor.io"
  paused = true

  settings {
    open       = ["80", "443"]
    closed     = ["21-23", "3306"]
    banners    = false
    authorized = true
  }
}

resource "watchfor_rdap_monitor" "rdap" {
  name      = "${var.name_prefix}rdap"
  target    = "watchfor.io"
  interval  = 86400
  locations = local.locations
  paused    = true

  settings {
    expiry_reminder_days = [30, 14, 7]
  }
}

resource "watchfor_safe_browsing_monitor" "safe_browsing" {
  name   = "${var.name_prefix}safe-browsing"
  target = "https://watchfor.io"
  paused = true
}

resource "watchfor_seo_monitor" "seo" {
  name      = "${var.name_prefix}seo"
  target    = "https://watchfor.io"
  interval  = 3600
  locations = local.locations
  paused    = true

  settings {
    pages    = ["https://watchfor.io/", "https://watchfor.io/pricing"]
    bots     = ["googlebot", "bingbot"]
    fetch_as = "googlebot-smartphone"
    track    = ["title", "canonical", "robots", "status"]
    defaults = {
      indexable = true
      canonical = "self"
      status    = 200
    }
    expect = var.map_of_objects ? {
      "https://watchfor.io/pricing" = { indexable = true }
    } : null
    check_sitemap = true
  }
}

resource "watchfor_sftp_monitor" "sftp" {
  name      = "${var.name_prefix}sftp"
  target    = "sftp.example.com"
  locations = local.locations
  paused    = true

  settings {
    port        = 22
    username    = "probe"
    password    = var.secret
    check_list  = true
    check_write = false
  }
}

resource "watchfor_sitemap_monitor" "sitemap" {
  name      = "${var.name_prefix}sitemap"
  target    = "https://watchfor.io/sitemap.xml"
  interval  = 1800
  locations = local.locations
  paused    = true

  settings {
    check_url_count     = 25
    capture_broken_urls = true
  }
}

resource "watchfor_smtp_monitor" "smtp" {
  name      = "${var.name_prefix}smtp"
  target    = "smtp.example.com"
  locations = local.locations
  paused    = true

  settings {
    port       = 587
    tls_mode   = "starttls"
    verify_tls = true
    username   = "probe@example.com"
    password   = var.secret
  }
}

resource "watchfor_ssl_monitor" "ssl" {
  name      = "${var.name_prefix}ssl"
  target    = "watchfor.io"
  interval  = 3600
  locations = local.locations
  paused    = true

  settings {
    port                 = 443
    server_name          = "watchfor.io"
    insecure             = false
    track_tls_grade      = true
    expiry_reminder_days = [30, 7, 1]
  }
}

resource "watchfor_tcp_monitor" "tcp" {
  name      = "${var.name_prefix}tcp"
  target    = "watchfor.io:443"
  locations = local.locations
  paused    = true

  settings {
    tls             = true
    timeout_seconds = 5
  }
}

resource "watchfor_udp_monitor" "udp" {
  name      = "${var.name_prefix}udp"
  target    = "pool.ntp.org:123"
  locations = local.locations
  paused    = true

  settings {
    # An NTP client request.
    query_base64 = "GwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
    packet_loss  = true
    packet_count = 5
  }
}

resource "watchfor_websocket_monitor" "websocket" {
  name      = "${var.name_prefix}websocket"
  target    = "wss://ws.example.com/socket"
  locations = local.locations
  paused    = true

  settings {
    check_ping     = true
    send_message   = "ping"
    expect_pattern = "pong"
  }
}

output "monitor_ids" {
  description = "Monitor ID by type, for the import step of the test."
  value = {
    api             = watchfor_api_monitor.api.id
    blacklist       = watchfor_blacklist_monitor.blacklist.id
    breach          = watchfor_breach_monitor.breach.id
    brotli          = watchfor_brotli_monitor.brotli.id
    browser         = watchfor_browser_monitor.browser.id
    cdn             = watchfor_cdn_monitor.cdn.id
    cms             = watchfor_cms_monitor.cms.id
    dns             = watchfor_dns_monitor.dns.id
    email_policy    = watchfor_email_policy_monitor.email_policy.id
    email_roundtrip = watchfor_email_roundtrip_monitor.email_roundtrip.id
    favicon         = watchfor_favicon_monitor.favicon.id
    ftp             = watchfor_ftp_monitor.ftp.id
    game            = watchfor_game_monitor.game.id
    grpc            = watchfor_grpc_monitor.grpc.id
    heartbeat       = watchfor_heartbeat_monitor.heartbeat.id
    http            = watchfor_http_monitor.http.id
    icmp            = watchfor_icmp_monitor.icmp.id
    imap            = watchfor_imap_monitor.imap.id
    integrity       = watchfor_integrity_monitor.integrity.id
    mcp             = watchfor_mcp_monitor.mcp.id
    mtr             = watchfor_mtr_monitor.mtr.id
    ntp             = watchfor_ntp_monitor.ntp.id
    playwright      = watchfor_playwright_monitor.playwright.id
    pop3            = watchfor_pop3_monitor.pop3.id
    ports           = watchfor_ports_monitor.ports.id
    rdap            = watchfor_rdap_monitor.rdap.id
    safe_browsing   = watchfor_safe_browsing_monitor.safe_browsing.id
    seo             = watchfor_seo_monitor.seo.id
    sftp            = watchfor_sftp_monitor.sftp.id
    sitemap         = watchfor_sitemap_monitor.sitemap.id
    smtp            = watchfor_smtp_monitor.smtp.id
    ssl             = watchfor_ssl_monitor.ssl.id
    tcp             = watchfor_tcp_monitor.tcp.id
    udp             = watchfor_udp_monitor.udp.id
    websocket       = watchfor_websocket_monitor.websocket.id
  }
}
