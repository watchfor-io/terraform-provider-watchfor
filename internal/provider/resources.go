package provider

import "github.com/hashicorp/terraform-plugin-framework/resource"

// resources lists every resource of the provider, each with its identity
// (identity.go): the parts of its import ID.
//
// One line per resource, sorted by resource name, and then one resource per
// monitor type (monitor_spec.go). Adding a resource means adding its line
// here and nothing else in shared code.
func resources() []func() resource.Resource {
	out := []func() resource.Resource{
		identified(newAlertRuleResource, alertRuleIdentity),                                    // watchfor_alert_rule
		identified(newContactResource, byID("contact")),                                        // watchfor_contact
		identified(newContactGroupResource, byID("contact group")),                             // watchfor_contact_group
		identified(newDefaultContactGroupResource, organizationSingleton),                      // watchfor_default_contact_group
		identified(newDefaultNotificationChannelResource, organizationSingleton),               // watchfor_default_notification_channel
		identified(newEscalationPolicyResource, byIntegerID("escalation policy")),              // watchfor_escalation_policy
		identified(newHomeAlertingResource, homeIdentity),                                      // watchfor_home_alerting
		identified(newHomeSettingsResource, homeIdentity),                                      // watchfor_home_settings
		identified(newHostResource, byID("host")),                                              // watchfor_host
		identified(newMaintenanceWindowResource, byID("maintenance window")),                   // watchfor_maintenance_window
		identified(newNotificationChannelResource, byIntegerID("notification channel")),        // watchfor_notification_channel
		identified(newOnCallOverrideResource, onCallOverrideIdentity),                          // watchfor_on_call_override
		identified(newOnCallScheduleResource, byIntegerID("on-call schedule")),                 // watchfor_on_call_schedule
		identified(newReportScheduleResource, reportScheduleIdentity),                          // watchfor_report_schedule
		identified(newSandboxGroupResource, byID("group of sandboxes")),                        // watchfor_sandbox_group
		identified(newSandboxKeyResource, sandboxKeyIdentity),                                  // watchfor_sandbox_key
		identified(newStatusPageResource, byID("status page")),                                 // watchfor_status_page
		identified(newStatusPageAnnouncementResource, statusPageChildIdentity("announcement")), // watchfor_status_page_announcement
		identified(newStatusPageComponentResource, statusPageChildIdentity("component")),       // watchfor_status_page_component
		identified(newStatusPageComponentOrderResource, componentOrderIdentity),                // watchfor_status_page_component_order
		identified(newVariableResource, variableIdentity),                                      // watchfor_variable
	}
	for _, spec := range monitorSpecs() {
		out = append(out, identified(newMonitorResource(spec), byID("monitor"))) // watchfor_<type>_monitor
	}
	return out
}

// Identities with more than one part, or with parts other than `id`.
var (
	alertRuleIdentity = identitySpec{parts: []identityPart{
		idPart("monitor_id", "ID of the monitor the rule belongs to (UUID)."),
		idPart("id", "ID of the alert rule (UUID)."),
	}}
	onCallOverrideIdentity = identitySpec{parts: []identityPart{
		integerIDPart("schedule_id", "ID of the on-call schedule."),
		integerIDPart("id", "ID of the override."),
	}}
	reportScheduleIdentity = identitySpec{parts: []identityPart{
		idPart("frequency", "`weekly` or `monthly`."),
	}}
	componentOrderIdentity = identitySpec{parts: []identityPart{
		idPart("status_page_id", "ID of the status page (UUID)."),
	}}
	homeIdentity = identitySpec{parts: []identityPart{
		idPart("home_id", "ID of the home (UUID)."),
	}}
	sandboxKeyIdentity = identitySpec{parts: []identityPart{
		idPart("group_id", "ID of the group of sandboxes the key belongs to (UUID)."),
		idPart("id", "ID of the key: 12 letters and digits."),
	}}
	variableIdentity = identitySpec{parts: []identityPart{
		idPart("name", "Name of the variable."),
	}}
	// organizationSingleton is a setting there is one of per organization.
	organizationSingleton = identitySpec{fixedImportID: defaultImportID}
)

func statusPageChildIdentity(object string) identitySpec {
	return identitySpec{parts: []identityPart{
		idPart("status_page_id", "ID of the status page (UUID)."),
		idPart("id", "ID of the "+object+" (UUID)."),
	}}
}
