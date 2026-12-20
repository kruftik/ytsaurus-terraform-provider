package dyntable

import (
	"github.com/hashicorp/terraform-plugin-framework/types"

	ytschema "go.ytsaurus.tech/yt/go/schema"
)

type ColumnModel struct {
	Name       types.String `tfsdk:"name"`
	Type       types.String `tfsdk:"type"`
	Key        types.Bool   `tfsdk:"key"`
	SortOrder  types.String `tfsdk:"sort_order"`
	Required   types.Bool   `tfsdk:"required"`
	Expression types.String `tfsdk:"expression"`
	Aggregate  types.String `tfsdk:"aggregate"`
	Lock       types.String `tfsdk:"lock"`
	Group      types.String `tfsdk:"group"`
}

type SchemaModel struct {
	Strict     types.Bool    `tfsdk:"strict"`
	UniqueKeys types.Bool    `tfsdk:"unique_keys"`
	Columns    []ColumnModel `tfsdk:"columns"`
}

func toYTSchema(m SchemaModel) ytschema.Schema {
	strict := m.Strict.ValueBool()
	s := ytschema.Schema{
		Strict:     &strict,
		UniqueKeys: m.UniqueKeys.ValueBool(),
	}
	for _, c := range m.Columns {
		col := ytschema.Column{
			Name:       c.Name.ValueString(),
			Type:       ytschema.Type(c.Type.ValueString()),
			Required:   c.Required.ValueBool(),
			Expression: c.Expression.ValueString(),
			Aggregate:  ytschema.AggregateFunction(c.Aggregate.ValueString()),
			Lock:       c.Lock.ValueString(),
			Group:      c.Group.ValueString(),
		}
		if c.Key.ValueBool() {
			col.SortOrder = ytschema.SortOrder(c.SortOrder.ValueString())
		}
		s.Columns = append(s.Columns, col)
	}
	return s
}

func fromYTSchema(s ytschema.Schema) SchemaModel {
	m := SchemaModel{
		Strict:     types.BoolValue(s.Strict == nil || *s.Strict),
		UniqueKeys: types.BoolValue(s.UniqueKeys),
	}
	for _, c := range s.Columns {
		key := c.SortOrder != ytschema.SortNone
		// Non-key columns get "ascending" to match the plan-time attribute
		// default, so reading the schema back produces no diff.
		sortOrder := "ascending"
		if key {
			sortOrder = string(c.SortOrder)
		}
		m.Columns = append(m.Columns, ColumnModel{
			Name:       types.StringValue(c.Name),
			Type:       types.StringValue(string(c.Type)),
			Key:        types.BoolValue(key),
			SortOrder:  types.StringValue(sortOrder),
			Required:   types.BoolValue(c.Required),
			Expression: stringOrNull(c.Expression),
			Aggregate:  stringOrNull(string(c.Aggregate)),
			Lock:       stringOrNull(c.Lock),
			Group:      stringOrNull(c.Group),
		})
	}
	return m
}

func stringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}
