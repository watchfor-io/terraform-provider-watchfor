package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                   = (*reportScheduleResource)(nil)
	_ resource.ResourceWithConfigure      = (*reportScheduleResource)(nil)
	_ resource.ResourceWithImportState    = (*reportScheduleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*reportScheduleResource)(nil)
)

type reportScheduleResource struct {
	client *client.Client
}

func newReportScheduleResource() resource.Resource {
	return &reportScheduleResource{}
}

type reportScheduleModel struct {
	Frequency  types.String `tfsdk:"frequency"`
	Enabled    types.Bool   `tfsdk:"enabled"`
	Recipients types.Set    `tfsdk:"recipients"`
}

func (r *reportScheduleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_report_schedule"
}

func (r *reportScheduleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The schedule of the weekly or the monthly report email: whether it is sent, and to whom.\n\n" +
			"Every organization has exactly one schedule per frequency. It cannot be created or deleted, only changed, so this resource behaves differently from the others:\n\n" +
			"- **Create** takes the schedule over and overwrites its current settings. There is nothing to import first, though importing works.\n" +
			"- **Destroy** switches the schedule off and removes its recipients. That is how the API describes a schedule nobody has set up.\n" +
			"- Declare each frequency at most once in a configuration. Two resources for the same frequency overwrite each other.\n\n" +
			"The weekly report is not part of every plan; the API refuses to switch it on where it is not.",
		Attributes: map[string]schema.Attribute{
			"frequency": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "`weekly` or `monthly`: which of the two schedules this is. Changing it replaces the resource: " +
					"the schedule it managed is switched off and emptied, and the other one is taken over.",
				Validators:    []validator.String{stringvalidator.OneOf(client.ReportWeekly, client.ReportMonthly)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"enabled": schema.BoolAttribute{
				Required:            true,
				MarkdownDescription: "Whether the report is sent. `true` needs at least one recipient.",
			},
			"recipients": schema.SetAttribute{
				ElementType:         types.StringType,
				Required:            true,
				MarkdownDescription: "Email addresses the report goes to, at most 5 (the plan can allow fewer). May be empty when `enabled = false`.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(5),
					setvalidator.ValueStringsAre(stringvalidator.RegexMatches(emailShape, "must be an email address")),
				},
			},
		},
	}
}

func (r *reportScheduleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState imports a schedule by its frequency.
func (r *reportScheduleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != client.ReportWeekly && req.ID != client.ReportMonthly {
		resp.Diagnostics.AddError("Invalid import ID", "A report schedule is imported by its frequency: weekly or monthly. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("frequency"), req.ID)...)
}

func (r *reportScheduleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config reportScheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !known(config.Enabled) || !known(config.Recipients) {
		return
	}
	if config.Enabled.ValueBool() && len(config.Recipients.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("recipients"), "A report that is sent needs a recipient",
			"`enabled = true` needs at least one address in `recipients`. To switch the report off, set `enabled = false`.")
	}
}

func (r *reportScheduleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan reportScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, "set up", &resp.State, &resp.Diagnostics)
}

func (r *reportScheduleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state reportScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	schedule, err := r.client.GetReportSchedule(ctx, state.Frequency.ValueString())
	if client.IsNotFound(err) {
		// The API lists both schedules for every organization; this is
		// reached only if it stops offering the frequency.
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the "+state.Frequency.ValueString()+" report schedule", err)
		return
	}
	refreshed := reportScheduleFromAPI(schedule)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *reportScheduleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan reportScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, "update", &resp.State, &resp.Diagnostics)
}

// Delete switches the schedule off and empties it: what the API reports for
// a schedule that was never set up.
func (r *reportScheduleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state reportScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.UpdateReportSchedule(ctx, state.Frequency.ValueString(), client.ReportScheduleUpdate{
		Enabled:    client.Value(false),
		Recipients: client.Value([]string{}),
	})
	if err != nil {
		addAPIError(&resp.Diagnostics, "switch off the "+state.Frequency.ValueString()+" report schedule", err)
	}
}

// write sends the whole schedule. Both fields go with every request: a
// partial one has side effects (the first recipient of an empty schedule
// switches it on, removing the last one switches it off).
func (r *reportScheduleResource) write(ctx context.Context, plan reportScheduleModel, verb string, state stateSetter, diags *diag.Diagnostics) {
	frequency := plan.Frequency.ValueString()
	recipients := setStrings(plan.Recipients)
	if recipients == nil {
		recipients = []string{}
	}
	stored, err := r.client.UpdateReportSchedule(ctx, frequency, client.ReportScheduleUpdate{
		Enabled:    client.Value(plan.Enabled.ValueBool()),
		Recipients: client.Value(recipients),
	})
	if err != nil {
		addAPIError(diags, verb+" the "+frequency+" report schedule", err)
		return
	}
	if problems := reportScheduleMismatches(plan, stored); len(problems) > 0 {
		// A schedule cannot be removed again: state gets what is stored, so
		// that the next plan shows the difference.
		actual := reportScheduleFromAPI(stored)
		diags.Append(state.Set(ctx, &actual)...)
		diags.AddError("The API did not store the report schedule as configured",
			storedDifferently(problems, "The schedule was changed to the stored values shown above."))
		return
	}
	diags.Append(state.Set(ctx, &plan)...)
}

// stateSetter is the part of tfsdk.State that write needs.
type stateSetter interface {
	Set(ctx context.Context, val any) diag.Diagnostics
}

// reportScheduleFromAPI maps an API schedule to the model.
func reportScheduleFromAPI(s *client.ReportSchedule) reportScheduleModel {
	return reportScheduleModel{
		Frequency:  types.StringValue(s.Frequency),
		Enabled:    types.BoolValue(s.Enabled),
		Recipients: stringSet(s.Recipients),
	}
}

// reportScheduleMismatches compares what the configuration set with what
// the API stored.
func reportScheduleMismatches(plan reportScheduleModel, s *client.ReportSchedule) []string {
	stored := reportScheduleFromAPI(s)
	var out mismatchList
	out.check("enabled", plan.Enabled, stored.Enabled)
	out.check("recipients", plan.Recipients, stored.Recipients)
	return out
}
