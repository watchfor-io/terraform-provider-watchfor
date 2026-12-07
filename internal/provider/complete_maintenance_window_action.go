package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ action.Action              = (*completeMaintenanceWindowAction)(nil)
	_ action.ActionWithConfigure = (*completeMaintenanceWindowAction)(nil)
)

type completeMaintenanceWindowAction struct {
	client *client.Client
}

func newCompleteMaintenanceWindowAction() action.Action { return &completeMaintenanceWindowAction{} }

type completeMaintenanceWindowModel struct {
	MaintenanceWindowID types.String `tfsdk:"maintenance_window_id"`
}

func (a *completeMaintenanceWindowAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_complete_maintenance_window"
}

func (a *completeMaintenanceWindowAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Ends a running maintenance window now, the dashboard's **End now**: alerts for its monitors resume at once, the uptime exclusion stops " +
			"at this moment instead of the planned end, and a status page notice of the window is marked completed. A recurring window ends only the current run; " +
			"the next one starts as scheduled.\n\n" +
			"Typical use: a pipeline opens a window for a deployment and ends it when the deployment is done, so the window does not mute alerts " +
			"for the rest of its planned duration. The window itself stays as configured: the resource has no difference afterwards.\n\n" +
			"A window that is not running (planned for later, switched off, or already over) is left as it is, with a warning, not an error: " +
			"a pipeline that runs twice, or a window that ran out on its own, does not fail the run.\n\n" + actionsNote,
		Attributes: map[string]schema.Attribute{
			"maintenance_window_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "ID of the maintenance window (UUID).",
				Validators:          []validator.String{uuidValidator{}},
			},
		},
	}
}

func (a *completeMaintenanceWindowAction) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	a.client = actionClient(req, resp)
}

func (a *completeMaintenanceWindowAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config completeMaintenanceWindowModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := config.MaintenanceWindowID.ValueString()
	resp.SendProgress(action.InvokeProgressEvent{Message: "Ending maintenance window " + id})
	window, err := a.client.CompleteMaintenanceWindow(ctx, id)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError("Maintenance window not found", "The organization has no maintenance window with the ID "+id+".")
	case client.IsConflict(err):
		resp.Diagnostics.AddWarning("The maintenance window is not running",
			fmt.Sprintf("Maintenance window %s was not running, so nothing was changed: it is planned for later, switched off, or already over. (%s)", id, apiMessage(err)))
	case err != nil:
		addAPIError(&resp.Diagnostics, "end maintenance window "+id, err)
	default:
		resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf("Maintenance window %q ended", window.Name)})
	}
}

// asAPIError is errors.As for *client.APIError.
func asAPIError(err error, target **client.APIError) bool {
	return errors.As(err, target)
}
