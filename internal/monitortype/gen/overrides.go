package main

import (
	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
)

// This file is the hand-maintained part of the typed monitor settings: what
// the catalog (GET /meta/monitor-types?include=schema) does not say and a
// Terraform schema needs.
//
// The catalog gives, per config key: the JSON Schema of the value (type,
// integer or fraction, bounds, lengths, enums, element types, nested
// properties and which are required), the default, and whether the key is a
// secret or read-only. All of that is generated. What is left here:
//
//   - which Terraform type to use where the API accepts several JSON types
//     (`unions`);
//   - keys that are server-owned but not marked read-only (`excluded`);
//   - attribute names that should not follow the API's key (`attrNames`);
//   - descriptions: the catalog's are written for REST callers, some fields
//     have none, and nested properties never do (`descriptions`,
//     `fallbackDescriptions`, `nestedDescriptions`);
//   - config keys the API accepts before the catalog lists them (`pending`);
//   - the grouping of types into families for the guides (`families`).
//
// Two rules of the generator are conventions, not catalog facts: an array of
// scalars becomes a set (the API does not say whether order matters; for
// every array today it does not), an array of objects becomes a list.
//
// The generator fails when an entry here matches nothing in the catalog, and
// when the catalog has a value shape it cannot map without an entry.

// GAP: where the API accepts several JSON types for one key, the catalog
// lists them (anyOf) but a Terraform attribute has one type. The kind named
// here is the one the provider exposes. Keyed by "type.key".
var unions = map[string]string{
	// A port list as text ("22, 80"), one number, or a list of strings and
	// numbers. Stored as a list of strings.
	"ports.open":   "StringSet",
	"ports.closed": "StringSet",
	// One string or a list of strings.
	"email_policy.dkimSelectors": "String",
	// A JSON object, or the same as a string. Stored as a string; write it
	// with jsonencode().
	"grpc.request_json": "String",
}

// Keys the catalog does not mark secret that the provider treats as
// credentials: sensitive, with a write-only twin, never read back. A
// request body often carries a token, and the API masks it on every read
// anyway, so reading it back never told anything. (Security review
// 2026-12-06.) Keyed by "type.key".
var secretKeys = map[string]bool{
	"http.requestBody": true,
	"api.requestBody":  true,
}

// Values that are not credentials but should not be shown: sensitive in
// the schema, read back like any value. Keyed by "type.key", or
// "type.key.property" for a property of the objects of a list. Empty on
// purpose: header and metadata values were considered (security review
// 2026-12-06) and left visible. Terraform writes `null` for every sensitive
// value into configuration it generates, and a header without its value is
// invalid, so every import of a monitor with headers would need hand
// editing. The API stores credential headers and metadata marked secret
// write-only and returns them masked; secrets in other headers belong in
// an organization variable referenced as {{NAME}}.
var sensitive = map[string]bool{}

// String properties of nested objects that get a write-only twin next to
// them (`value_wo` with `value_wo_version`; see package secret, Twin). Keyed
// by "type.key.property", or by "key.property" for every type. Header and
// metadata values stay readable and not sensitive (see `sensitive` above
// for why); the twin is the way to keep one that is a credential out of the
// plan and the state without moving it into an organization variable.
var writeOnlyTwins = map[string]bool{
	"requestHeaders.value": true,
	"grpc.metadata.value":  true,
}

// GAP: config keys the API accepts that the catalog does not list yet,
// with the schema and description the catalog will serve. The generator
// fails as soon as the catalog lists one of them: delete the entry then.
// Keyed by monitor type. Empty: the last ones, acceptedStatusCodes
// (http, api) and tlsBrowserMode (http, api, mcp, websocket, grpc), are in
// the catalog since 2026-12-07. The table stays for the next key that
// needs it.
var pending = map[string][]catalog.ConfigField{}

// Keys that are server-owned state and say so only in their description,
// without the catalog's read_only flag. Empty: the last one,
// grpc.services_baseline, is marked read-only by the API since 2026-12-06.
// The table stays for the next key that needs it.
var excluded = map[string]string{}

// attrNames maps an API key to its attribute name where the plain
// camelCase → snake_case conversion is not the name we want. The API mixes
// key styles (timeoutSeconds, timeout_s); the provider does not.
var attrNames = map[string]string{
	"timeout_s": "timeout_seconds",
}

const maskedNote = "The API stores credential values encrypted and returns `[redacted]` for them; the provider then keeps the value from your configuration, so a change made outside Terraform is not detected. After an import the value is the literal `[redacted]`, which the API reads as \"keep the stored value\"."

const maskedBodyNote = "The API never returns the body (it often carries tokens) and answers `[redacted]`; the provider then keeps the value from your configuration, so a change made outside Terraform is not detected. After an import the value is the literal `[redacted]`, which the API reads as \"keep the stored body\"."

// descriptions replaces catalog descriptions that explain the REST calling
// convention ("send [redacted] back", "null removes it") instead of the
// setting, or that describe a JSON shape the attribute does not have.
// Keyed by "type.key", or by "key" for every type that has the key.
var descriptions = map[string]string{
	"acceptedStatusCodes": "Status codes that count as up: groups such as `2xx`, exact codes such as `401`, and ranges such as `200-399`. " +
		"They are written into the monitor's default status rule when the monitor is created, and the rule follows when they change, " +
		"unless the rule was edited by hand: an edited rule is left as it is. Left out, the default rule accepts `2xx` and `3xx`.",
	"tlsBrowserMode": "Check the certificate like a browser: when the server sends its certificate without the intermediate, fetch the intermediate " +
		"from the certificate's AIA address (as browsers do) and verify the completed chain against the usual trusted roots. The check then " +
		"passes and the `tls.chain_incomplete` metric reports the gap. Nothing else is relaxed: expired, self-signed, untrusted or wrong-host " +
		"certificates still fail. `false`: an incomplete chain fails the check, as it does for API clients.",
	"http.botProtectionAsWarning": "Report a check that the site's bot protection answers instead of the site (a challenge or block page that the protection's own header or page proves, with a status below 500) " +
		"as a warning, not an outage: the check is partial with `metrics['http.bot_blocked']` = 1, the default rule \"Blocked by bot protection\" opens a warning " +
		"(degraded, no downtime), and the status and body-match rules skip the check. A 5xx, a 403 or 429 without the protection's marker, a reset or a timeout are still outages. " +
		"Turning it on also gives the monitor that warning rule. Left out when the monitor is created, the API turns it on, unless `accepted_status_codes` accepts 403, 405 or 429. " +
		"A monitor created before the setting existed has no value, which counts as `false`, and so does removing the argument from a configuration that had set it: " +
		"to keep it on, leave `true` in the configuration.",
	"requestBody":              "Request body. `{{NAME}}` references an organization variable or secret. " + maskedBodyNote,
	"requestHeaders":           "Request headers, in the order they are sent. Reference credentials as `{{NAME}}` (an organization variable or secret) instead of writing them here: the value of a credential header (Authorization, Cookie, X-API-Key, *token*, *secret*, …) is otherwise stored in the Terraform state.",
	"api.assertions":           "Conditions the response must meet, at most 50. The check fails when one does not hold.",
	"api.extractions":          "Values read from the JSON response body and charted as metrics, at most 20.",
	"grpc.metadata":            "Metadata sent with every call of the check, at most 32 entries.",
	"grpc.request_json":        "Call mode: the request message as a JSON object in protojson form, e.g. `jsonencode({ name = \"probe\" })`.",
	"http.keywordValue":        "Text the response body must contain (`keyword_mode = \"contains\"`) or must not contain (`not_contains`). The API compiles it into the matching regular expression; do not set it together with `fail_if_body_matches_regexp` or `fail_if_body_not_matches_regexp`.",
	"ports.open":               "Ports that must be open: ports and ranges as strings, e.g. `[\"22\", \"443\", \"8000-8100\"]`. Write ranges that do not overlap or touch: the API joins them. At least one port in `open` or `closed` is required.",
	"ports.closed":             "Ports that must be closed, in the same format; closed and filtered (no answer) both pass. A port in both lists must be open. The ports of both lists together count against the plan's ports-per-monitor limit.",
	"ports.authorized":         "Must be `true`: you own this host or have permission to check its ports. Recorded in the organization's activity log.",
	"expiryReminderDays":       "Whole days (1–365, up to 5 values, e.g. `[14, 3]`): while a certificate- or domain-expiry incident is open and unacknowledged, its notification is sent again once when that many days are left.",
	"seo.defaults":             "What every page is expected to be. Server default: indexable, canonical `self`, status 200.",
	"seo.expect":               "Expectations per page, keyed by the page's URL (a URL from `pages`). An attribute left out uses `defaults`.",
	"integrity.pageThresholds": "Sensitivity per page: a map from a URL in `pages` to the percent (1–100) of visible text that may change. Other pages use `text_change_threshold`.",
}

// GAP: the smallest number of entries of a list or set where the catalog's
// schema has no minItems and the API does not store fewer. Keyed like
// `descriptions`.
var minItems = map[string]int{
	// The API stores no empty list (it means 2xx and 3xx, as when the key is
	// left out), so `[]` would be "configured [], the API stored nothing".
	"acceptedStatusCodes": 1,
}

// Keys whose catalog default is what the API stores on create only under a
// condition: the description says the condition, and no "Server default"
// line follows it. The catalog default stays the field's Default, which an
// import compares with (a stored value equal to it is not imported). Keyed by
// "type.key".
var conditionalDefaults = map[string]bool{
	// true on a new http monitor, unless acceptedStatusCodes accepts 403,
	// 405 or 429; no value (false) on a monitor created before the key.
	"http.botProtectionAsWarning": true,
}

// GAP: the catalog has no description for these fields. Used only while the
// catalog has none; the generator refuses a field without any description.
// Keyed like `descriptions`.
var fallbackDescriptions = map[string]string{
	"method":          "HTTP method of the request.",
	"followRedirects": "Follow redirects and judge the final response.",
	"authType":        "Authentication of the request: `basic` and `digest` use `auth_username` and the password, `bearer` the bearer token.",

	"dns.queryType":      "DNS record type to query.",
	"dns.captureRecords": "Keep the returned records with every check result.",

	"email_policy.checkSpf":   "Check the domain's SPF record.",
	"email_policy.checkDmarc": "Check the domain's DMARC record.",
	"email_policy.checkDkim":  "Check the DKIM records of the selectors in `dkim_selectors`.",

	"email_roundtrip.smtpTlsMode":      "TLS of the sending connection: `starttls` (usually port 587) or `implicit` (usually port 465).",
	"email_roundtrip.smtpVerifyTls":    "Verify the certificate of the sending server.",
	"email_roundtrip.receiveProtocol":  "Protocol used to fetch the test message.",
	"email_roundtrip.receiveTlsMode":   "TLS of the receiving connection.",
	"email_roundtrip.receiveVerifyTls": "Verify the certificate of the receiving server.",
	"email_roundtrip.mailbox":          "Folder the test message is expected in, e.g. `INBOX`.",

	"ftp.port":      "Port of the FTP server.",
	"ftp.username":  "Login name.",
	"ftp.secure":    "Use FTP over TLS (FTPS).",
	"sftp.port":     "Port of the SSH server.",
	"sftp.username": "Login name.",

	"heartbeat.scheduleMode":   "`period`: a ping is expected every `period_seconds`. `cron`: a ping is expected at the times of `cron_expression`.",
	"heartbeat.periodSeconds":  "Period mode: seconds between expected pings.",
	"heartbeat.graceSeconds":   "Seconds a ping may be late before the monitor alerts.",
	"heartbeat.cronExpression": "Cron mode: a 5-field cron expression, evaluated in `timezone`.",
	"heartbeat.timezone":       "Cron mode: IANA time zone of the cron expression, e.g. `Europe/Berlin`.",

	"mtr.protocol": "Protocol of the probes.",

	"ssl.insecure":   "Skip verification of the certificate chain.",
	"ssl.port":       "Port to connect to.",
	"ssl.serverName": "Server name sent in the TLS handshake (SNI), when it differs from the target.",

	"tcp.tls": "Connect with TLS.",

	"websocket.checkPing": "Send a WebSocket ping after the handshake and measure the reply.",
}

// GAP: nested properties have no description in the catalog. Keyed by
// "type.key.property", or by "key.property".
var nestedDescriptions = map[string]string{
	"requestHeaders.key":   "Header name.",
	"requestHeaders.value": "Header value. `{{NAME}}` references an organization variable or secret. " + maskedNote,

	"api.assertions.source":   "What the assertion looks at.",
	"api.assertions.property": "The header name for `header`, the JSONPath for `json_body`; leave it out for the other sources.",
	"api.assertions.operator": "How the value is compared.",
	"api.assertions.value":    "The value to compare with, as a string. Leave it out for `exists` and `not_exists`.",

	"api.extractions.name": "Metric name: lowercase letters, digits and underscores. The value is charted as `api.extract.<name>`.",
	"api.extractions.path": "JSONPath of the value in the response body.",

	"grpc.assertions.path":  "JSONPath of the field in the response message.",
	"grpc.assertions.op":    "How the value is compared, e.g. `eq`, `ne`, `contains`, `exists`.",
	"grpc.assertions.value": "The value to compare with, as a string.",

	"grpc.metadata.key":    "Metadata key, lower case (a-z, 0-9, `_`, `-`, `.`). `grpc-*` and `content-type` are reserved.",
	"grpc.metadata.value":  "Metadata value. " + maskedNote,
	"grpc.metadata.secret": "Store the value encrypted and never return it. Left out, the key's name decides (`authorization`, `x-api-key`, … are secret).",

	"seo.defaults.indexable": "Whether search engines may index the page.",
	"seo.defaults.canonical": "`self` (absent or pointing at the page itself), `any`, or an absolute URL.",
	"seo.defaults.status":    "Expected HTTP status, 100–599.",
	"seo.expect.indexable":   "Whether search engines may index the page.",
	"seo.expect.canonical":   "`self` (absent or pointing at the page itself), `any`, or an absolute URL.",
	"seo.expect.status":      "Expected HTTP status, 100–599.",
}

// GAP: the catalog has no grouping of monitor types. The families drive the
// per-family guide pages; every type belongs to exactly one.
var families = []struct {
	ID    string
	Title string
	Intro string
	Types []string
}{
	{"web", "Web and API monitors", "HTTP endpoints, APIs with assertions, WebSocket, gRPC and MCP servers, and checks of what a site serves (sitemap, favicon, CDN, compression, CMS).", []string{"http", "api", "websocket", "grpc", "mcp", "sitemap", "favicon", "cdn", "brotli", "cms"}},
	{"browser", "Browser and page monitors", "Checks that load pages in a real browser or compare them with a baseline: Core Web Vitals, scripted browser checks, page integrity and SEO.", []string{"browser", "playwright", "integrity", "seo"}},
	{"network", "Network monitors", "Reachability and latency below HTTP: TCP and UDP ports, ping, traceroute, DNS, NTP, open-port policy and game servers.", []string{"tcp", "udp", "icmp", "mtr", "dns", "ntp", "ports", "game"}},
	{"security", "Certificate, domain and reputation monitors", "Expiry and reputation: TLS certificates, domain registration, breach lists, blocklists, Safe Browsing and email authentication records.", []string{"ssl", "rdap", "breach", "blacklist", "safe_browsing", "email_policy"}},
	{"email", "Email monitors", "Mail servers and delivery: SMTP, IMAP, POP3 and a full send-and-receive round trip.", []string{"smtp", "imap", "pop3", "email_roundtrip"}},
	{"files", "File transfer monitors", "FTP and SFTP servers: connect, log in and optionally list, write and measure speed.", []string{"ftp", "sftp"}},
	{"heartbeat", "Heartbeat and cron monitors", "Jobs that report in: WatchFor expects a ping on a schedule and alerts when it does not arrive.", []string{"heartbeat"}},
}
