//go:build generate

// Package tools pins the code generators this repository runs. They have
// their own module so that their dependencies stay out of the provider's.
package tools

import (
	// Documentation generation.
	_ "github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs"
	// Known vulnerabilities of the provider's dependencies and of the Go
	// standard library it is built with (make vulncheck, CI).
	_ "golang.org/x/vuln/cmd/govulncheck"
)
