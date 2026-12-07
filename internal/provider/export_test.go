package provider

import "github.com/watchfor-io/terraform-provider-watchfor/internal/settings"

// Exported for the tests in package provider_test.

// ChannelTypes is the hand-written table of notification channel settings.
func ChannelTypes() []settings.Type { return channelTypes }

// ChannelTypeNames is every channel type, including email.
func ChannelTypeNames() []string { return channelTypeNames() }
