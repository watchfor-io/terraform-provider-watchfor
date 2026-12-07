package provider

import "github.com/hashicorp/terraform-plugin-framework/action"

// actions lists every action of the provider.
//
// One line per action, sorted by action name. Actions need Terraform 1.14
// or later; older Terraform versions and OpenTofu load the provider and
// ignore them.
func actions() []func() action.Action {
	return []func() action.Action{
		newCheckNowAction,                  // watchfor_check_now
		newCompleteMaintenanceWindowAction, // watchfor_complete_maintenance_window
		newPauseMonitorsAction,             // watchfor_pause_monitors
		newResumeMonitorsAction,            // watchfor_resume_monitors
		newSendTestNotificationAction,      // watchfor_send_test_notification
	}
}
