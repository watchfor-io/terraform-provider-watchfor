package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ action.Action              = (*sendTestNotificationAction)(nil)
	_ action.ActionWithConfigure = (*sendTestNotificationAction)(nil)
)

type sendTestNotificationAction struct {
	client *client.Client
}

func newSendTestNotificationAction() action.Action {
	return &sendTestNotificationAction{}
}

type sendTestNotificationModel struct {
	ChannelID types.Int64  `tfsdk:"channel_id"`
	Severity  types.String `tfsdk:"severity"`
}

func (a *sendTestNotificationAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_send_test_notification"
}

func (a *sendTestNotificationAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sends one test notification through a notification channel, the dashboard's **Send test**. The message is marked as a test, " +
			"is delivered whether or not the channel is linked to a contact group, and is listed in the delivery log as a test.\n\n" +
			"The action fails when the receiving service refuses the message, so a channel with a wrong webhook URL or token fails the run that created it " +
			"instead of the first real incident.\n\n" +
			"The API allows one test per channel per minute (per five minutes on the Free plan) and 30 per organization per hour (10 on Free). " +
			"Inside a channel's minute the provider waits and sends the test then; over the hourly budget the action fails with the API's message. " +
			"Trigger it on `after_create` (and `after_update` when that is wanted), not on every run.\n\n" +
			"Actions need Terraform 1.14 or later. OpenTofu and older Terraform versions cannot invoke them; the rest of the provider works there unchanged.",
		Attributes: map[string]schema.Attribute{
			"channel_id": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "ID of the notification channel to test.",
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
			"severity": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "How the test is labeled: `warning` or `critical`. Left out, `warning`.",
				Validators:          []validator.String{stringvalidator.OneOf("warning", "critical")},
			},
		},
	}
}

func (a *sendTestNotificationAction) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	a.client = actionClient(req, resp)
}

func (a *sendTestNotificationAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config sendTestNotificationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := config.ChannelID.ValueInt64()

	resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf("Sending a test notification through channel %d", id)})
	result, err := a.client.TestNotificationChannel(ctx, id, config.Severity.ValueString())
	if client.IsNotFound(err) {
		resp.Diagnostics.AddError("Notification channel not found", fmt.Sprintf("This organization has no notification channel with the ID %d.", id))
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("send a test notification through channel %d", id), err)
		return
	}
	if !result.OK {
		reason := "The API gave no reason."
		if result.Error != nil && *result.Error != "" {
			reason = *result.Error
		}
		resp.Diagnostics.AddError("The test notification was not delivered",
			fmt.Sprintf("WatchFor sent a test notification through channel %d and the receiving service did not accept it: %s\n\n"+
				"Check the channel's address and credentials. The channel itself is saved as configured.", id, reason))
		return
	}
	resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf("Test notification delivered (%s)", result.Severity)})
}
