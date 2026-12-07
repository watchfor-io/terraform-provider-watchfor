package e2e_test

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// What TestExamples needs for the organization-level resources besides the
// prefix on every `name`: identities that are not a free text name, and
// settings there is one of per organization.
var (
	// The name of a watchfor_variable after the run's prefix was put in
	// front of it.
	prefixedVariableName = regexp.MustCompile(`(resource\s+"watchfor_variable"\s+"[^"]+"\s*\{[^}]*?\bname\s*=\s*")tf-acc-[A-Za-z0-9]+-`)
	// The email address of a watchfor_contact.
	contactEmail = regexp.MustCompile(`(resource\s+"watchfor_contact"\s+"[^"]+"\s*\{[^}]*?\bemail\s*=\s*"[^"@]+)@`)
)

// uniqueIdentities makes the identities of an example's objects unique to
// the run where the `name` prefix cannot:
//
//   - the name of a variable is capital letters, digits and `_`, so
//     `tf-acc-<random>-NAME` becomes `TF_ACC_<RANDOM>_NAME`, which is also
//     what the sweeper of variables looks for;
//   - the email address of a contact is unique in an organization, so it
//     gets the random part of the prefix as a `+` tag.
//
// prefix is the prefix of the run: `tf-acc-<random>-`.
func uniqueIdentities(example, prefix string) string {
	random := strings.TrimSuffix(strings.TrimPrefix(prefix, acctest.NamePrefix), "-")
	example = prefixedVariableName.ReplaceAllString(example, "${1}TF_ACC_"+strings.ToUpper(random)+"_")
	return contactEmail.ReplaceAllString(example, "${1}+"+strings.ToLower(random)+"@")
}

// envReportSchedules opts in to the examples that change the report
// schedules of the test organization.
const envReportSchedules = "WATCHFOR_ACC_REPORT_SCHEDULES"

// envOrganizationDefaults opts in to the examples that move the default
// notification channel or the default contact group of the test
// organization. While they run, a new monitor or channel of any other test
// would get the wrong group: run them when nothing else uses the
// organization.
const envOrganizationDefaults = "WATCHFOR_ACC_ORGANIZATION_DEFAULTS"

// borrowOrganizationDefaults is called for an example before it is applied.
// An example with a watchfor_default_* resource changes which channel or
// group is the organization's default. It runs only with
// WATCHFOR_ACC_ORGANIZATION_DEFAULTS=1. The function it returns puts the
// defaults back; it must run before the example is destroyed, because the
// default channel and the default group cannot be deleted. It is nil for
// every other example.
func borrowOrganizationDefaults(t *testing.T, example string) func() {
	t.Helper()
	if !strings.Contains(example, `resource "watchfor_default_`) {
		return nil
	}
	if os.Getenv(envOrganizationDefaults) == "" {
		t.Skipf("the example moves a default of the organization; set %s=1 to run it (when nothing else uses the organization)", envOrganizationDefaults)
	}
	c := acctest.Client(t)
	ctx := context.Background()
	channels, err := c.ListNotificationChannels(ctx)
	if err != nil {
		t.Fatalf("reading the notification channels: %v", err)
	}
	groups, err := c.ListContactGroups(ctx)
	if err != nil {
		t.Fatalf("reading the contact groups: %v", err)
	}
	return func() {
		for _, ch := range channels {
			if ch.IsDefault {
				if _, err := c.UpdateNotificationChannel(ctx, ch.ID, client.NotificationChannelUpdate{IsDefault: client.Value(true)}); err != nil {
					t.Errorf("making channel %d the default again: %v", ch.ID, err)
				}
			}
		}
		for _, g := range groups {
			if g.IsDefault {
				if _, err := c.UpdateContactGroup(ctx, g.ID, client.ContactGroupUpdate{IsDefault: client.Value(true)}); err != nil {
					t.Errorf("making contact group %s the default again: %v", g.ID, err)
				}
			}
		}
	}
}

// borrowOrganizationState is called for an example before it is applied.
// An example with a report schedule changes a setting there is one of per
// organization: two runs at the same time would overwrite each other. It
// runs only with WATCHFOR_ACC_REPORT_SCHEDULES=1 (one leg of the test
// matrix), and both schedules are put back when the test ends, after the
// example was destroyed.
func borrowOrganizationState(t *testing.T, example string) {
	t.Helper()
	if !strings.Contains(example, `resource "watchfor_report_schedule"`) {
		return
	}
	if os.Getenv(envReportSchedules) == "" {
		t.Skipf("the example changes the organization's report schedules; set %s=1 to run it (one run at a time)", envReportSchedules)
	}
	c := acctest.Client(t)
	before, err := c.ListReportSchedules(context.Background())
	if err != nil {
		t.Fatalf("reading the report schedules: %v", err)
	}
	t.Cleanup(func() {
		for _, s := range before {
			recipients := s.Recipients
			if recipients == nil {
				recipients = []string{}
			}
			_, err := c.UpdateReportSchedule(context.Background(), s.Frequency, client.ReportScheduleUpdate{
				Enabled:    client.Value(s.Enabled),
				Recipients: client.Value(recipients),
			})
			if err != nil {
				t.Errorf("restoring the %s report schedule: %v", s.Frequency, err)
			}
		}
	})
}

func TestUniqueIdentities(t *testing.T) {
	t.Parallel()
	in := `resource "watchfor_variable" "url" {
  name  = "tf-acc-aB3dE5fG7h-STAGING_URL"
  value = "x"
}

resource "watchfor_api_monitor" "api" {
  name = "tf-acc-aB3dE5fG7h-API"
}

resource "watchfor_variable" "password" {
  secret = true
  name   = "tf-acc-aB3dE5fG7h-LOGIN_PASSWORD"
}

resource "watchfor_contact" "jane" {
  name  = "tf-acc-aB3dE5fG7h-Jane Doe"
  email = "jane.doe@example.com"
}

resource "watchfor_report_schedule" "monthly" {
  recipients = ["ops@example.com"]
}
`
	want := `resource "watchfor_variable" "url" {
  name  = "TF_ACC_AB3DE5FG7H_STAGING_URL"
  value = "x"
}

resource "watchfor_api_monitor" "api" {
  name = "tf-acc-aB3dE5fG7h-API"
}

resource "watchfor_variable" "password" {
  secret = true
  name   = "TF_ACC_AB3DE5FG7H_LOGIN_PASSWORD"
}

resource "watchfor_contact" "jane" {
  name  = "tf-acc-aB3dE5fG7h-Jane Doe"
  email = "jane.doe+ab3de5fg7h@example.com"
}

resource "watchfor_report_schedule" "monthly" {
  recipients = ["ops@example.com"]
}
`
	if got := uniqueIdentities(in, "tf-acc-aB3dE5fG7h-"); got != want {
		t.Errorf("uniqueIdentities:\n%s\nwant:\n%s", got, want)
	}
}
