package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/checkly/checkly-go-sdk/v2"
)

var heartbeatMonitorTimeUnitValues = allowedValues[string]{
	{Value: "seconds"},
	{Value: "minutes"},
	{Value: "hours"},
	{Value: "days"},
}

var (
	_ resource.Resource                 = (*HeartbeatMonitorResource)(nil)
	_ resource.ResourceWithConfigure    = (*HeartbeatMonitorResource)(nil)
	_ resource.ResourceWithUpgradeState = (*HeartbeatMonitorResource)(nil)
	_ resource.ResourceWithImportState  = (*HeartbeatMonitorResource)(nil)
	_ resource.ResourceWithMoveState    = (*HeartbeatMonitorResource)(nil)
)

// NewHeartbeatMonitorResource returns a new checkly_heartbeat_monitor
// resource.
func NewHeartbeatMonitorResource() resource.Resource {
	return &HeartbeatMonitorResource{}
}

// HeartbeatMonitorResource implements the checkly_heartbeat_monitor resource.
type HeartbeatMonitorResource struct {
	client checkly.Client
}

// HeartbeatMonitorResourceModel describes the resource data model.
type HeartbeatMonitorResourceModel struct {
	ID                        types.String `tfsdk:"id"`
	Name                      types.String `tfsdk:"name"`
	Description               types.String `tfsdk:"description"`
	Activated                 types.Bool   `tfsdk:"activated"`
	Muted                     types.Bool   `tfsdk:"muted"`
	Tags                      types.Set    `tfsdk:"tags"`
	AlertSettings             types.Object `tfsdk:"alert_settings"`
	UseGlobalAlertSettings    types.Bool   `tfsdk:"use_global_alert_settings"`
	Heartbeat                 types.Object `tfsdk:"heartbeat"`
	AlertChannelSubscriptions types.Set    `tfsdk:"alert_channel_subscriptions"`
	TriggerIncident           types.Object `tfsdk:"trigger_incident"`
}

// HeartbeatMonitorHeartbeatModel describes the heartbeat attribute data model.
type HeartbeatMonitorHeartbeatModel struct {
	Period     types.Int64  `tfsdk:"period"`
	PeriodUnit types.String `tfsdk:"period_unit"`
	Expression types.String `tfsdk:"expression"`
	Timezone   types.String `tfsdk:"timezone"`
	Grace      types.Int64  `tfsdk:"grace"`
	GraceUnit  types.String `tfsdk:"grace_unit"`
	PingToken  types.String `tfsdk:"ping_token"`
}

var heartbeatMonitorHeartbeatAttrTypes = map[string]attr.Type{
	"period":      types.Int64Type,
	"period_unit": types.StringType,
	"expression":  types.StringType,
	"timezone":    types.StringType,
	"grace":       types.Int64Type,
	"grace_unit":  types.StringType,
	"ping_token":  types.StringType,
}

func (r *HeartbeatMonitorResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_heartbeat_monitor"
}

func (r *HeartbeatMonitorResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version:     sdkv2SchemaVersion + 1,
		Description: "Heartbeats allows you to monitor your cron jobs and set up alerting, so you get a notification when things break or slow down.",
		Attributes: withCommonCheckAttributes(map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The ID of the monitor.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "The name of the monitor.",
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
				Description: "A description of the monitor.",
			},
			triggerIncidentAttributeName: makeTriggerIncidentSchema(),
			alertSettingsAttributeName: makeAlertSettingsAttributeSchema(AlertSettingsAttributeSchemaOptions{
				Subject: subjectMonitor,
			}),
			"heartbeat": schema.SingleNestedAttribute{
				Required:    true,
				Description: "The heartbeat schedule and grace period.",
				Validators: []validator.Object{
					heartbeatMonitorDurationValidator{},
				},
				Attributes: map[string]schema.Attribute{
					"period": schema.Int64Attribute{
						Optional:    true,
						Description: "How often you expect a ping to the ping URL. The combination of `period` and `period_unit` must be between 30 seconds and 365 days. Required when `expression` is not set, and can't be combined with `expression`.",
						Validators: []validator.Int64{
							int64validator.AlsoRequires(path.MatchRelative().AtParent().AtName("period_unit")),
						},
					},
					"period_unit": schema.StringAttribute{
						Optional:    true,
						Description: "The unit of `period`. " + heartbeatMonitorTimeUnitValues.String() + " Required with `period`.",
						Validators: []validator.String{
							stringvalidator.OneOf(heartbeatMonitorTimeUnitValues.Values()...),
							stringvalidator.AlsoRequires(path.MatchRelative().AtParent().AtName("period")),
						},
					},
					"expression": schema.StringAttribute{
						Optional: true,
						Description: "A cron expression that sets when you expect a ping, such as `0 15 * * 1-5` for 15:00 on every weekday. " +
							"It has five fields: minute, hour, day of month, month and day of week, and is read in `timezone`. " +
							"Each time it matches, a ping is expected within `grace`. Must be at most `255` characters. " +
							"The day of month or the day of week must be `*`. Requires a `grace` greater than `0`. Can't be combined with `period` or `period_unit`.",
						Validators: []validator.String{
							stringvalidator.ConflictsWith(
								path.MatchRelative().AtParent().AtName("period"),
								path.MatchRelative().AtParent().AtName("period_unit"),
							),
							heartbeatMonitorExpressionValidator{},
						},
					},
					"timezone": schema.StringAttribute{
						Optional: true,
						Description: "The IANA time zone that `expression` is read in, such as `Europe/Berlin`. Defaults to `UTC`. " +
							"Requires `expression`.",
						Validators: []validator.String{
							stringvalidator.AlsoRequires(path.MatchRelative().AtParent().AtName("expression")),
						},
					},
					"grace": schema.Int64Attribute{
						Required:    true,
						Description: "How long Checkly should wait before triggering any alerts when a ping does not arrive within the set period, or after each match of `expression`. Must be at least `0`, and the combination of `grace` and `grace_unit` must be at most 365 days. Must be greater than `0` when `expression` is set.",
						Validators: []validator.Int64{
							int64validator.AtLeast(0),
						},
					},
					"grace_unit": schema.StringAttribute{
						Required:    true,
						Description: "The unit of `grace`. " + heartbeatMonitorTimeUnitValues.String(),
						Validators: []validator.String{
							stringvalidator.OneOf(heartbeatMonitorTimeUnitValues.Values()...),
						},
					},
					"ping_token": schema.StringAttribute{
						Optional:    true,
						Sensitive:   true,
						Computed:    true,
						Description: "A custom lowercase UUID with hyphens to generate your ping URL from, such as `22868839-8450-4010-9241-1ea83a2e425f`. Checkly will expect a ping to `https://ping.checklyhq.com/[PING_TOKEN]`. If not set, Checkly generates one.",
						Validators: []validator.String{
							uuidValidator{},
						},
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.UseStateForUnknown(),
						},
					},
				},
			},
			alertChannelSubscriptionAttributeName: makeAlertChannelSubscriptionSchema(AlertChannelSubscriptionAttributeSchemaOptions{
				Subject: subjectMonitor,
			}),
		}, CommonCheckAttributeSchemaOptions{Subject: subjectMonitor, NoDegradedState: true}),
	}
}

// UpgradeState upgrades state written by the provider's SDK v2
// implementation; see sdkv2StateUpgraders.
func (r *HeartbeatMonitorResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	return sdkv2StateUpgraders(ctx, r)
}

func (r *HeartbeatMonitorResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *HeartbeatMonitorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan HeartbeatMonitorResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	monitor := heartbeatMonitorFromModel(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	apiCtx, cancel := contextWithAPITimeout(ctx)
	defer cancel()

	result, err := r.client.CreateHeartbeatMonitor(apiCtx, monitor)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Unable to Create Heartbeat Monitor", err)
		return
	}

	plan.ID = types.StringValue(result.ID)
	heartbeatMonitorToModel(ctx, result, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *HeartbeatMonitorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state HeartbeatMonitorResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiCtx, cancel := contextWithAPITimeout(ctx)
	defer cancel()

	monitor, err := r.client.GetHeartbeatMonitor(apiCtx, state.ID.ValueString())
	if err != nil {
		if isNotFoundError(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		addAPIError(&resp.Diagnostics, "Unable to Read Heartbeat Monitor", err)
		return
	}

	heartbeatMonitorToModel(ctx, monitor, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *HeartbeatMonitorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan HeartbeatMonitorResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	monitor := heartbeatMonitorFromModel(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	apiCtx, cancel := contextWithAPITimeout(ctx)
	defer cancel()

	result, err := r.client.UpdateHeartbeatMonitor(apiCtx, plan.ID.ValueString(), monitor)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Unable to Update Heartbeat Monitor", err)
		return
	}

	heartbeatMonitorToModel(ctx, result, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *HeartbeatMonitorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state HeartbeatMonitorResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiCtx, cancel := contextWithAPITimeout(ctx)
	defer cancel()

	err := r.client.DeleteHeartbeatMonitor(apiCtx, state.ID.ValueString())
	if err != nil {
		if isNotFoundError(err) {
			return
		}
		addAPIError(&resp.Diagnostics, "Unable to Delete Heartbeat Monitor", err)
		return
	}
}

func (r *HeartbeatMonitorResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// MoveState enables `moved` blocks from the legacy checkly_heartbeat resource
// type. Both resource types share the exact same schema, so the source state
// can be used as the target state without transformation.
func (r *HeartbeatMonitorResource) MoveState(ctx context.Context) []resource.StateMover {
	return renamedResourceStateMovers(ctx, r, "checkly_heartbeat", "checkly_heartbeat_monitor")
}

// heartbeatMonitorFromModel converts the resource model to its API
// representation.
func heartbeatMonitorFromModel(ctx context.Context, model *HeartbeatMonitorResourceModel, diags *diag.Diagnostics) checkly.HeartbeatMonitor {
	monitor := checkly.HeartbeatMonitor{
		ID:                        model.ID.ValueString(),
		Name:                      model.Name.ValueString(),
		Activated:                 model.Activated.ValueBool(),
		Muted:                     model.Muted.ValueBool(),
		Tags:                      stringsFromSet(ctx, model.Tags, diags),
		AlertSettings:             alertSettingsFromObject(ctx, model.AlertSettings, diags),
		UseGlobalAlertSettings:    model.UseGlobalAlertSettings.ValueBool(),
		Heartbeat:                 heartbeatMonitorHeartbeatFromObject(ctx, model.Heartbeat, diags),
		AlertChannelSubscriptions: alertChannelSubscriptionsFromSet(ctx, model.AlertChannelSubscriptions, diags),
		TriggerIncident:           triggerIncidentFromObject(ctx, model.TriggerIncident, diags),
	}

	// An empty description is not tracked by the Checkly API; it is
	// equivalent to no description at all.
	if description := model.Description.ValueString(); description != "" {
		monitor.Description = &description
	}

	return monitor
}

// heartbeatMonitorToModel updates the model to match the API representation
// of the monitor. The model must hold prior values (the plan on
// create/update, the state on read); they are preserved for attributes that
// the API does not track or echo faithfully.
func heartbeatMonitorToModel(ctx context.Context, c *checkly.HeartbeatMonitor, model *HeartbeatMonitorResourceModel, diags *diag.Diagnostics) {
	model.Name = types.StringValue(c.Name)

	if c.Description != nil {
		model.Description = types.StringValue(*c.Description)
	} else {
		model.Description = types.StringValue("")
	}

	model.Activated = types.BoolValue(c.Activated)
	model.Muted = types.BoolValue(c.Muted)

	model.Tags = setFromStrings(ctx, c.Tags, diags)

	model.AlertSettings = alertSettingsToObject(ctx, c.AlertSettings, model.AlertSettings, diags)
	model.UseGlobalAlertSettings = types.BoolValue(c.UseGlobalAlertSettings)
	model.Heartbeat = heartbeatMonitorHeartbeatToObject(ctx, c.Heartbeat, model.Heartbeat, diags)
	model.AlertChannelSubscriptions = alertChannelSubscriptionsToSet(ctx, c.AlertChannelSubscriptions, diags)
	model.TriggerIncident = triggerIncidentToObject(ctx, c.TriggerIncident, diags)
}

// heartbeatMonitorHeartbeatFromObject converts the heartbeat attribute value
// to its API representation.
func heartbeatMonitorHeartbeatFromObject(ctx context.Context, obj types.Object, diags *diag.Diagnostics) checkly.Heartbeat {
	model := objectAs[HeartbeatMonitorHeartbeatModel](ctx, obj, diags)
	if model == nil {
		return checkly.Heartbeat{}
	}

	return checkly.Heartbeat{
		Period:     int(model.Period.ValueInt64()),
		PeriodUnit: checkly.HeartbeatUnit(model.PeriodUnit.ValueString()),
		Expression: model.Expression.ValueString(),
		Timezone:   model.Timezone.ValueString(),
		Grace:      int(model.Grace.ValueInt64()),
		GraceUnit:  checkly.HeartbeatUnit(model.GraceUnit.ValueString()),
		PingToken:  model.PingToken.ValueString(),
	}
}

// heartbeatMonitorHeartbeatToObject converts the API representation of a
// heartbeat to the heartbeat attribute value. A cron heartbeat has no period
// and a period heartbeat no expression or time zone, so those map to null.
// The prior value is kept for an expression and a time zone that the API
// reports in its normalized form, so that they do not show a diff.
func heartbeatMonitorHeartbeatToObject(ctx context.Context, heartbeat checkly.Heartbeat, prior types.Object, diags *diag.Diagnostics) types.Object {
	priorModel := HeartbeatMonitorHeartbeatModel{Expression: types.StringNull(), Timezone: types.StringNull()}
	if !prior.IsNull() && !prior.IsUnknown() {
		if m := objectAs[HeartbeatMonitorHeartbeatModel](ctx, prior, diags); m != nil {
			priorModel = *m
		}
	}

	obj, d := types.ObjectValue(heartbeatMonitorHeartbeatAttrTypes, map[string]attr.Value{
		"period":      int64ValueOrNull(heartbeat.Period),
		"period_unit": stringValueOrNull(string(heartbeat.PeriodUnit)),
		"expression":  heartbeatMonitorExpression(heartbeat.Expression, priorModel.Expression),
		"timezone":    heartbeatMonitorTimezone(heartbeat, priorModel.Timezone),
		"grace":       types.Int64Value(int64(heartbeat.Grace)),
		"grace_unit":  types.StringValue(string(heartbeat.GraceUnit)),
		"ping_token":  types.StringValue(heartbeat.PingToken),
	})
	diags.Append(d...)

	return obj
}

// normalizeHeartbeatMonitorExpression returns a cron expression the way the
// API stores it: trimmed, with one space between its fields.
func normalizeHeartbeatMonitorExpression(expression string) string {
	return strings.Join(strings.FieldsFunc(expression, isAPIWhitespace), " ")
}

// heartbeatMonitorExpression converts the cron expression from the API, which
// stores it normalized. The prior value is kept when it normalizes to the
// same expression.
func heartbeatMonitorExpression(value string, prior types.String) types.String {
	if value != "" && !prior.IsNull() && !prior.IsUnknown() && normalizeHeartbeatMonitorExpression(prior.ValueString()) == value {
		return prior
	}

	return stringValueOrNull(value)
}

// heartbeatMonitorTimezone converts the time zone of a cron heartbeat from
// the API, which stores canonical names and reports an unset time zone as
// "UTC". A period heartbeat has no time zone.
func heartbeatMonitorTimezone(heartbeat checkly.Heartbeat, prior types.String) types.String {
	if heartbeat.Expression == "" {
		return types.StringNull()
	}

	return maintenanceWindowTimezone(heartbeat.Timezone, prior)
}

// maxHeartbeatMonitorExpressionLength is the API's limit on the length of a
// cron expression.
const maxHeartbeatMonitorExpressionLength = 255

// heartbeatMonitorExpressionError returns the message the API rejects the
// shape of a cron expression with, or an empty string. The API parses each
// field itself on apply.
func heartbeatMonitorExpressionError(expression string) string {
	fields := strings.Split(normalizeHeartbeatMonitorExpression(expression), " ")
	switch {
	case utf16Length(expression) > maxHeartbeatMonitorExpressionLength:
		return fmt.Sprintf("A cron expression must be at most %d characters, got: %d.", maxHeartbeatMonitorExpressionLength, utf16Length(expression))
	case len(fields) != 5:
		return "A cron expression has five fields: minute, hour, day of month, month and day of week."
	case fields[2] != "*" && fields[4] != "*":
		return "A cron expression restricts the day of month or the day of week, not both: one of them must be *."
	}
	return ""
}

var _ validator.String = heartbeatMonitorExpressionValidator{}

// heartbeatMonitorExpressionValidator rejects at plan time a cron expression
// whose shape the API rejects.
type heartbeatMonitorExpressionValidator struct{}

func (v heartbeatMonitorExpressionValidator) Description(ctx context.Context) string {
	return "value must be a cron expression of five fields that restricts the day of month or the day of week, not both"
}

func (v heartbeatMonitorExpressionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v heartbeatMonitorExpressionValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	if message := heartbeatMonitorExpressionError(req.ConfigValue.ValueString()); message != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Cron Expression", message)
	}
}

var _ validator.Object = heartbeatMonitorDurationValidator{}

// heartbeatMonitorDurationValidator validates the schedule and grace of the
// heartbeat attribute. It needs a period or an expression. The period must be
// between 30 seconds and 365 days, the grace period must be at most 365 days,
// and greater than 0 with an expression.
type heartbeatMonitorDurationValidator struct{}

func (v heartbeatMonitorDurationValidator) Description(ctx context.Context) string {
	return "period or expression must be set, period must be between 30 seconds and 365 days, and grace must be less than 365 days, and greater than 0 with an expression"
}

func (v heartbeatMonitorDurationValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v heartbeatMonitorDurationValidator) ValidateObject(ctx context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	attrs := req.ConfigValue.Attributes()

	if attrs["period"].IsNull() && attrs["expression"].IsNull() {
		resp.Diagnostics.AddAttributeError(
			req.Path,
			"Missing Heartbeat Schedule",
			"A heartbeat needs either period and period_unit, or a cron expression.",
		)
	}

	period, periodOk := heartbeatMonitorDuration(attrs["period"], attrs["period_unit"])
	if periodOk && (period < 30*time.Second || period > 365*24*time.Hour) {
		resp.Diagnostics.AddAttributeError(
			req.Path.AtName("period"),
			"Invalid Attribute Value",
			"period must be between 30 seconds and 365 days",
		)
	}

	grace, graceOk := heartbeatMonitorDuration(attrs["grace"], attrs["grace_unit"])
	if graceOk && grace > 365*24*time.Hour {
		resp.Diagnostics.AddAttributeError(
			req.Path.AtName("grace"),
			"Invalid Attribute Value",
			"grace must be less than 365 days",
		)
	}

	expression, ok := attrs["expression"].(types.String)
	if graceOk && grace <= 0 && ok && !expression.IsNull() && !expression.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			req.Path.AtName("grace"),
			"Invalid Attribute Value",
			"A heartbeat with a cron expression needs a grace greater than 0.",
		)
	}
}

// heartbeatMonitorDuration combines an amount and a unit attribute value into
// a duration. It reports false when either value is null, unknown or not a
// valid unit, in which case there is nothing to validate.
func heartbeatMonitorDuration(amountValue, unitValue attr.Value) (time.Duration, bool) {
	amount, ok := amountValue.(types.Int64)
	if !ok || amount.IsNull() || amount.IsUnknown() {
		return 0, false
	}

	unit, ok := unitValue.(types.String)
	if !ok || unit.IsNull() || unit.IsUnknown() {
		return 0, false
	}

	var unitDuration time.Duration
	switch unit.ValueString() {
	case "seconds":
		unitDuration = time.Second
	case "minutes":
		unitDuration = time.Minute
	case "hours":
		unitDuration = time.Hour
	case "days":
		unitDuration = 24 * time.Hour
	default:
		return 0, false
	}

	return time.Duration(amount.ValueInt64()) * unitDuration, true
}
