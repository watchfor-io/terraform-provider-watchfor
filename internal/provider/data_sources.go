package provider

import "github.com/hashicorp/terraform-plugin-framework/datasource"

// dataSources lists every data source of the provider.
//
// One line per data source, sorted by data source name.
func dataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newContactGroupDataSource,         // watchfor_contact_group
		newContactGroupsDataSource,        // watchfor_contact_groups
		newEscalationPoliciesDataSource,   // watchfor_escalation_policies
		newEscalationPolicyDataSource,     // watchfor_escalation_policy
		newHomeDataSource,                 // watchfor_home
		newHomesDataSource,                // watchfor_homes
		newHostsDataSource,                // watchfor_hosts
		newLocationsDataSource,            // watchfor_locations
		newMemberDataSource,               // watchfor_member
		newMembersDataSource,              // watchfor_members
		newMonitorDataSource,              // watchfor_monitor
		newMonitorTypesDataSource,         // watchfor_monitor_types
		newMonitorsDataSource,             // watchfor_monitors
		newNotificationChannelDataSource,  // watchfor_notification_channel
		newNotificationChannelsDataSource, // watchfor_notification_channels
		newOnCallScheduleDataSource,       // watchfor_on_call_schedule
		newOnCallSchedulesDataSource,      // watchfor_on_call_schedules
		newOrganizationDataSource,         // watchfor_organization
		newPlanDataSource,                 // watchfor_plan
		newSandboxGroupDataSource,         // watchfor_sandbox_group
		newSandboxGroupsDataSource,        // watchfor_sandbox_groups
		newStatusPageDataSource,           // watchfor_status_page
		newStatusPagesDataSource,          // watchfor_status_pages
		newThirdPartyServiceDataSource,    // watchfor_third_party_service
		newThirdPartyServicesDataSource,   // watchfor_third_party_services
	}
}
