package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/monitortype"
)

var (
	_ datasource.DataSource              = (*monitorTypesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*monitorTypesDataSource)(nil)
)

type monitorTypesDataSource struct {
	client *client.Client
}

func newMonitorTypesDataSource() datasource.DataSource {
	return &monitorTypesDataSource{}
}

type monitorTypesModel struct {
	Type  types.String `tfsdk:"type"`
	IDs   types.List   `tfsdk:"ids"`
	Types types.List   `tfsdk:"types"`
}

var (
	configKeyAttrTypes = map[string]attr.Type{
		"key":         types.StringType,
		"argument":    types.StringType,
		"type":        types.StringType,
		"secret":      types.BoolType,
		"read_only":   types.BoolType,
		"default":     types.StringType,
		"description": types.StringType,
	}
	alertMetricAttrTypes = map[string]attr.Type{
		"metric":               types.StringType,
		"label":                types.StringType,
		"value_type":           types.StringType,
		"recommended_operator": types.StringType,
		"example_value":        types.StringType,
		"default_severity":     types.StringType,
		"region_scoped":        types.BoolType,
	}
	ruleConditionAttrTypes = map[string]attr.Type{
		"key":      types.StringType,
		"argument": types.StringType,
		"equals":   types.StringType,
	}
	defaultRuleAttrTypes = map[string]attr.Type{
		"name":            types.StringType,
		"metric":          types.StringType,
		"operator":        types.StringType,
		"value":           types.StringType,
		"severity":        types.StringType,
		"requires_config": types.ObjectType{AttrTypes: ruleConditionAttrTypes},
	}
	monitorTypeAttrTypes = map[string]attr.Type{
		"type":                types.StringType,
		"label":               types.StringType,
		"description":         types.StringType,
		"target_format":       types.StringType,
		"target_example":      types.StringType,
		"resource":            types.StringType,
		"config_keys":         types.ListType{ElemType: types.ObjectType{AttrTypes: configKeyAttrTypes}},
		"alert_metrics":       types.ListType{ElemType: types.ObjectType{AttrTypes: alertMetricAttrTypes}},
		"default_alert_rules": types.ListType{ElemType: types.ObjectType{AttrTypes: defaultRuleAttrTypes}},
	}
)

func (d *monitorTypesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor_types"
}

func (d *monitorTypesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computedString := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: description}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The monitor types WatchFor has, as the API lists them now: for each type the format of its target, its config keys, the metrics an alert rule " +
			"can watch and the alert rules a new monitor gets.\n\n" +
			"The [Monitor types](../guides/monitor-types.md) guide shows the same for the provider version you are reading. This data source asks the API, " +
			"so it also shows what was added since that version was released.",
		Attributes: map[string]schema.Attribute{
			"type": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Return only this type, e.g. `http`. Left out, every type is returned. An unknown type is an error.",
			},
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "The type IDs, sorted. The resource of type `x` is `watchfor_x_monitor`.",
			},
			"types": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The monitor types, sorted by `type`.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"type":           computedString("Type ID, e.g. `http`."),
						"label":          computedString("Display name."),
						"description":    computedString("What a monitor of this type checks."),
						"target_format":  computedString("The format of `target`."),
						"target_example": computedString("An example `target`."),
						"resource":       computedString("The resource of the type, e.g. `watchfor_http_monitor`."),
						"config_keys": schema.ListNestedAttribute{
							Computed:            true,
							MarkdownDescription: "The settings of the type, in the API's order.",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"key": computedString("The key in the API's `config` object."),
									"argument": computedString("Where this provider version sets the key: an argument of the resource's `settings` block (`settings.timeout_seconds`) or of the " +
										"monitor itself (`confirmation_threshold`). Null when it has none: a read-only key, or one that is newer than the provider and can be set through `config_json`."),
									"type":        computedString("`string`, `number`, `boolean`, `enum`, `array` or `object`."),
									"secret":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the key is a credential that the API never returns."},
									"read_only":   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the server sets the key and ignores it on write."},
									"default":     computedString("The server's default, as JSON. Null when there is none."),
									"description": computedString("What the setting does, in the API's words. Null when the API has no description."),
								},
							},
						},
						"alert_metrics": schema.ListNestedAttribute{
							Computed:            true,
							MarkdownDescription: "The metrics a `watchfor_alert_rule` of a monitor of this type can watch.",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"metric":               computedString("The value for `metric`."),
									"label":                computedString("What the metric measures."),
									"value_type":           computedString("`boolean`, `number` or `status_groups`."),
									"recommended_operator": computedString("The usual `operator`."),
									"example_value":        computedString("An example `value`."),
									"default_severity":     computedString("The severity rules on this metric usually have."),
									"region_scoped":        schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether a rule on this metric can be limited to `regions`."},
								},
							},
						},
						"default_alert_rules": schema.ListNestedAttribute{
							Computed:            true,
							MarkdownDescription: "The alert rules WatchFor creates with a new monitor of this type (system rules; see `adopt_system_rule` of `watchfor_alert_rule`).",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"name":     computedString("Name of the rule."),
									"metric":   computedString("The metric it watches."),
									"operator": computedString("Its operator."),
									"value":    computedString("Its threshold."),
									"severity": computedString("`critical` or `warning`."),
									"requires_config": schema.SingleNestedAttribute{
										Computed: true,
										MarkdownDescription: "The setting the rule depends on: WatchFor creates the rule only for a monitor whose setting has this value. " +
											"Null when every new monitor of the type gets the rule.",
										Attributes: map[string]schema.Attribute{
											"key":      computedString("The config key, as the API names it (`botProtectionAsWarning`)."),
											"argument": computedString("Where this provider version sets it (`settings.bot_protection_as_warning`)."),
											"equals":   computedString("The value, as JSON (`true`, `\"health\"`)."),
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func (d *monitorTypesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *monitorTypesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model monitorTypesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	cat, err := d.client.MonitorTypes(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the monitor type catalog", err)
		return
	}

	selected := cat.Types
	if known(model.Type) {
		t, ok := cat.Lookup(model.Type.ValueString())
		if !ok {
			resp.Diagnostics.AddAttributeError(path.Root("type"), "Unknown monitor type",
				"The API has no monitor type "+quoted(model.Type.ValueString())+". Its types are: "+strings.Join(cat.TypeIDs(), ", ")+".")
			return
		}
		selected = []catalog.MonitorType{t}
	}

	ids := make([]string, 0, len(selected))
	objects := make([]attr.Value, 0, len(selected))
	for _, t := range selected {
		ids = append(ids, t.Type)
		objects = append(objects, monitorTypeObject(t))
	}
	model.IDs = stringList(ids)
	model.Types = types.ListValueMust(types.ObjectType{AttrTypes: monitorTypeAttrTypes}, objects)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func monitorTypeObject(t catalog.MonitorType) attr.Value {
	keys := make([]attr.Value, 0, len(t.ConfigFields))
	for _, f := range t.ConfigFields {
		keys = append(keys, types.ObjectValueMust(configKeyAttrTypes, map[string]attr.Value{
			"key":         types.StringValue(f.Key),
			"argument":    argumentFor(t.Type, f),
			"type":        types.StringValue(f.Type),
			"secret":      types.BoolValue(f.Secret),
			"read_only":   types.BoolValue(f.ReadOnly),
			"default":     optionalString(string(f.DefaultValue())),
			"description": optionalString(f.Description),
		}))
	}
	metrics := make([]attr.Value, 0, len(t.AlertMetrics))
	for _, m := range t.AlertMetrics {
		metrics = append(metrics, types.ObjectValueMust(alertMetricAttrTypes, map[string]attr.Value{
			"metric":               types.StringValue(m.Metric),
			"label":                types.StringValue(m.Label),
			"value_type":           types.StringValue(m.ValueType),
			"recommended_operator": types.StringValue(m.RecommendedOperator),
			"example_value":        types.StringValue(m.ExampleValue),
			"default_severity":     types.StringValue(m.DefaultSeverity),
			"region_scoped":        types.BoolValue(m.RegionScoped),
		}))
	}
	rules := make([]attr.Value, 0, len(t.DefaultAlertRules))
	for _, r := range t.DefaultAlertRules {
		rules = append(rules, types.ObjectValueMust(defaultRuleAttrTypes, map[string]attr.Value{
			"name":            types.StringValue(r.Name),
			"metric":          types.StringValue(r.Metric),
			"operator":        types.StringValue(r.Operator),
			"value":           types.StringValue(r.Value),
			"severity":        types.StringValue(r.Severity),
			"requires_config": ruleConditionObject(t.Type, r.RequiresConfig),
		}))
	}
	return types.ObjectValueMust(monitorTypeAttrTypes, map[string]attr.Value{
		"type":                types.StringValue(t.Type),
		"label":               types.StringValue(t.Label),
		"description":         types.StringValue(t.Description),
		"target_format":       types.StringValue(t.TargetFormat),
		"target_example":      types.StringValue(t.TargetExample),
		"resource":            types.StringValue("watchfor_" + t.Type + "_monitor"),
		"config_keys":         types.ListValueMust(types.ObjectType{AttrTypes: configKeyAttrTypes}, keys),
		"alert_metrics":       types.ListValueMust(types.ObjectType{AttrTypes: alertMetricAttrTypes}, metrics),
		"default_alert_rules": types.ListValueMust(types.ObjectType{AttrTypes: defaultRuleAttrTypes}, rules),
	})
}

// alertingArguments are the config keys every type has, which are
// arguments of the monitor itself.
var alertingArguments = map[string]string{
	keyNotificationGroupIDs:  "notification_group_ids",
	keyConfirmationThreshold: "confirmation_threshold",
	keyDurationWindow:        "duration_window",
	keyRepeatIntervalSeconds: "repeat_interval_seconds",
}

// ruleConditionObject is the requires_config of a default rule; null for a
// rule every new monitor gets.
func ruleConditionObject(typ string, c *catalog.RuleCondition) attr.Value {
	if c == nil {
		return types.ObjectNull(ruleConditionAttrTypes)
	}
	return types.ObjectValueMust(ruleConditionAttrTypes, map[string]attr.Value{
		"key":      types.StringValue(c.Key),
		"argument": argumentFor(typ, catalog.ConfigField{Key: c.Key}),
		"equals":   types.StringValue(string(c.Equals)),
	})
}

// argumentFor says where this provider version sets a config key.
func argumentFor(typ string, f catalog.ConfigField) types.String {
	if arg, ok := alertingArguments[f.Key]; ok {
		return types.StringValue(arg)
	}
	if mt, ok := monitortype.Lookup(typ); ok {
		for _, field := range mt.Fields {
			if field.Key == f.Key {
				return types.StringValue("settings." + field.Attr)
			}
		}
	}
	return types.StringNull()
}

func optionalString(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}
