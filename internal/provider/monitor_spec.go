package provider

import (
	"context"
	"slices"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/monitortype"
)

// One resource per monitor type: watchfor_http_monitor, watchfor_dns_monitor,
// … Each has the attributes every monitor has and one `settings` block with
// the settings of its own type, nothing of the other types.
//
// The types, their settings and their documentation come from the catalog
// snapshot (internal/catalog) and the table generated from it
// (internal/monitortype); nothing here is written for one type, apart from
// the GAP lists below.
//
// Why not one resource with a block per type: Terraform and the framework
// handle every attribute and block of a resource for every instance on every
// plan, set or not. With the blocks of all 35 types a monitor was a large
// object, and a plan of thousands of monitors spent most of its work and
// memory on blocks that were not set (docs/ARCHITECTURE.md, "Large
// configurations"). A resource per type is as wide as its own type.

// GAP: the catalog does not say which monitor types take a target and
// locations from the caller. Until it does, these are the types that differ
// from the rule "target and locations are required".
var (
	// The API assigns the target (the ping path), and the schedule in the
	// settings takes the place of the interval and the locations.
	typesWithServerTarget = []string{typeHeartbeat}
	// WatchFor chooses the locations.
	typesWithServerLocations = []string{"ports", "safe_browsing"}
)

// locationMode is how a monitor type gets its probe locations.
type locationMode uint8

const (
	locationsRequired locationMode = iota // the configuration chooses them
	locationsServer                       // WatchFor chooses them; read-only
	locationsNone                         // the type has none
)

// monitorSpec is one monitor type as a resource.
type monitorSpec struct {
	// name is the API's type id, e.g. "http".
	name    string
	catalog catalog.MonitorType
	// settings are the type's settings; hasSettings is false for a type
	// without any (no `settings` block then).
	settings    monitortype.Type
	hasSettings bool
	// target: the configuration sets the target. interval: the type has a
	// check interval. pingURL: the type has a ping URL (heartbeat).
	target, interval, pingURL bool
	locations                 locationMode
	// secrets: the settings hold a credential.
	secrets bool

	once      sync.Once
	attrTypes map[string]attr.Type
}

// resourceName is the resource type name without the provider prefix.
func (s *monitorSpec) resourceName() string { return s.name + "_monitor" }

var monitorSpecs = sync.OnceValue(func() []*monitorSpec {
	var out []*monitorSpec
	for _, t := range catalog.Get().Types {
		s := &monitorSpec{name: t.Type, catalog: t, target: true, interval: true, locations: locationsRequired}
		s.settings, s.hasSettings = monitortype.Lookup(t.Type)
		if slices.Contains(typesWithServerTarget, t.Type) {
			s.target, s.interval, s.pingURL, s.locations = false, false, true, locationsNone
		}
		if slices.Contains(typesWithServerLocations, t.Type) {
			s.locations = locationsServer
		}
		for _, f := range s.settings.Fields {
			s.secrets = s.secrets || f.Secret
		}
		out = append(out, s)
	}
	return out
})

// monitorSpecFor returns the spec of a monitor type.
func monitorSpecFor(name string) (*monitorSpec, bool) {
	for _, s := range monitorSpecs() {
		if s.name == name {
			return s, true
		}
	}
	return nil, false
}

// monitorModel is a monitor as the resource code works with it: every
// attribute any monitor type has. The attributes a type does not have stay
// null and are not part of its schema; toObject and fromObject convert
// between this and the type's own state object.
type monitorModel struct {
	ID                    types.String
	Name                  types.String
	Type                  types.String // the spec's type; not an attribute
	Target                types.String
	Interval              types.Int64
	Locations             types.Set
	SchedulingStrategy    types.String
	Tags                  types.Set
	Description           types.String
	Paused                types.Bool
	NotificationGroupIDs  types.List
	ConfirmationThreshold types.Int64
	DurationWindow        types.Int64
	RepeatIntervalSeconds types.Int64
	ConfigJSON            jsontypes.Normalized
	PingURL               types.String
	CreatedAt             timetypes.RFC3339
	Settings              types.Object
}

// settingsOf returns the settings object and the settings of the monitor's
// type; ok is false for a type without settings.
func (m *monitorModel) settingsOf() (types.Object, monitortype.Type, bool) {
	mt, ok := monitortype.Lookup(m.Type.ValueString())
	if !ok {
		return types.Object{}, monitortype.Type{}, false
	}
	obj := m.Settings
	if obj.IsNull() {
		// The model's zero value has no attribute types; a null is a null.
		obj = types.ObjectNull(mt.AttrTypes())
	}
	return obj, mt, true
}

// values maps the model to the attributes of the spec's schema.
func (s *monitorSpec) values(m monitorModel) map[string]attr.Value {
	v := map[string]attr.Value{
		"id":                      m.ID,
		"name":                    m.Name,
		"tags":                    m.Tags,
		"description":             m.Description,
		"paused":                  m.Paused,
		"notification_group_ids":  m.NotificationGroupIDs,
		"confirmation_threshold":  m.ConfirmationThreshold,
		"duration_window":         m.DurationWindow,
		"repeat_interval_seconds": m.RepeatIntervalSeconds,
		"config_json":             m.ConfigJSON,
		"created_at":              m.CreatedAt,
	}
	if s.target {
		v["target"] = m.Target
	}
	if s.interval {
		v["interval"] = m.Interval
	}
	if s.locations != locationsNone {
		v["locations"] = m.Locations
		v["scheduling_strategy"] = m.SchedulingStrategy
	}
	if s.pingURL {
		v["ping_url"] = m.PingURL
	}
	if s.hasSettings {
		v["settings"] = m.Settings
	}
	return v
}

// toObject is the state object of a monitor of the spec's type. A value the
// model leaves at its zero value becomes the attribute's null.
func (s *monitorSpec) toObject(ctx context.Context, m monitorModel) (types.Object, diag.Diagnostics) {
	attrTypes := s.objectAttrTypes(ctx)
	values := s.values(m)
	for name, t := range attrTypes {
		if v, ok := values[name]; !ok || v == nil || (v.IsNull() && !t.Equal(v.Type(ctx))) {
			null, err := t.ValueFromTerraform(ctx, tftypes.NewValue(t.TerraformType(ctx), nil))
			if err != nil {
				var diags diag.Diagnostics
				diags.AddError("Internal error", "null value of "+name+": "+err.Error())
				return types.Object{}, diags
			}
			values[name] = null
		}
	}
	return types.ObjectValue(attrTypes, values)
}

// fromObject reads a state, plan or configuration object of the spec's
// type into the model.
func (s *monitorSpec) fromObject(obj types.Object) monitorModel {
	a := obj.Attributes()
	str := func(name string) types.String {
		if v, ok := a[name].(types.String); ok {
			return v
		}
		return types.StringNull()
	}
	num := func(name string) types.Int64 {
		if v, ok := a[name].(types.Int64); ok {
			return v
		}
		return types.Int64Null()
	}
	m := monitorModel{
		ID:                    str("id"),
		Name:                  str("name"),
		Type:                  types.StringValue(s.name),
		Target:                str("target"),
		Interval:              num("interval"),
		Locations:             types.SetNull(types.StringType),
		SchedulingStrategy:    str("scheduling_strategy"),
		Tags:                  types.SetNull(types.StringType),
		Description:           str("description"),
		Paused:                types.BoolNull(),
		NotificationGroupIDs:  types.ListNull(types.StringType),
		ConfirmationThreshold: num("confirmation_threshold"),
		DurationWindow:        num("duration_window"),
		RepeatIntervalSeconds: num("repeat_interval_seconds"),
		ConfigJSON:            jsontypes.NewNormalizedNull(),
		PingURL:               str("ping_url"),
		CreatedAt:             timetypes.NewRFC3339Null(),
		Settings:              types.ObjectNull(map[string]attr.Type{}), // replaced below for a type with settings
	}
	if v, ok := a["locations"].(types.Set); ok {
		m.Locations = v
	}
	if v, ok := a["tags"].(types.Set); ok {
		m.Tags = v
	}
	if v, ok := a["paused"].(types.Bool); ok {
		m.Paused = v
	}
	if v, ok := a["notification_group_ids"].(types.List); ok {
		m.NotificationGroupIDs = v
	}
	if v, ok := a["config_json"].(jsontypes.Normalized); ok {
		m.ConfigJSON = v
	}
	if v, ok := a["created_at"].(timetypes.RFC3339); ok {
		m.CreatedAt = v
	}
	if v, ok := a["settings"].(types.Object); ok {
		m.Settings = v
	}
	return m
}

// objectAttrTypes are the attribute types of the spec's state object.
func (s *monitorSpec) objectAttrTypes(_ context.Context) map[string]attr.Type {
	s.once.Do(func() {
		if t, ok := monitorSchema(s).Type().(attr.TypeWithAttributeTypes); ok {
			s.attrTypes = t.AttributeTypes()
		}
	})
	return s.attrTypes
}

// valueGetter is a plan, a state or a configuration.
type valueGetter interface {
	Get(ctx context.Context, target any) diag.Diagnostics
}

// readModel reads a whole plan, state or configuration into the model.
func (s *monitorSpec) readModel(ctx context.Context, from valueGetter) (monitorModel, diag.Diagnostics) {
	var obj types.Object
	diags := from.Get(ctx, &obj)
	if diags.HasError() {
		return monitorModel{}, diags
	}
	return s.fromObject(obj), diags
}

// writeState stores the model as the resource's state.
func (s *monitorSpec) writeState(ctx context.Context, state *tfsdk.State, m monitorModel) diag.Diagnostics {
	obj, diags := s.toObject(ctx, m)
	if diags.HasError() {
		return diags
	}
	diags.Append(state.Set(ctx, obj)...)
	return diags
}
