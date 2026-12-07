package e2e_test

import (
	"slices"
	"testing"
)

func TestVariablesWithoutDefault(t *testing.T) {
	t.Parallel()
	config := `
variable "token" {
  type      = string
  sensitive = true
}

variable "monitors" {
  type = map(object({
    target = string
    http   = optional(object({ timeout_seconds = optional(number) }))
  }))
  default = {
    "Website" = { target = "https://example.com" }
  }
}

variable "private_key" {
  type = string
}

resource "watchfor_http_monitor" "x" {
  name = "default = not a variable"
}
`
	got := variablesWithoutDefault(config)
	if want := []string{"token", "private_key"}; !slices.Equal(got, want) {
		t.Errorf("variablesWithoutDefault = %v, want %v", got, want)
	}
}
