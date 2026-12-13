// Package ent provides PostgreSQL persistence and an Ent schema mixin for i18n.
package ent

import (
	"time"

	entgo "entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"entgo.io/ent/schema/mixin"
)

const TableName = "i18n_translations"

// TranslationMixin describes one translation form per row. Mix it into a
// service-owned Ent schema and keep the table migration in that service.
type TranslationMixin struct{ mixin.Schema }

func (TranslationMixin) Fields() []entgo.Field {
	return []entgo.Field{
		field.String("domain").NotEmpty().MaxLen(128),
		field.String("key").NotEmpty().MaxLen(128),
		field.String("locale").NotEmpty().MaxLen(64),
		field.String("form").NotEmpty().MaxLen(8),
		field.Text("value").NotEmpty(),
		field.Time("created_at").Default(time.Now).Immutable().Annotations(entsql.Annotation{DefaultExpr: "CURRENT_TIMESTAMP"}),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now).Annotations(entsql.Annotation{DefaultExpr: "CURRENT_TIMESTAMP"}),
	}
}

func (TranslationMixin) Indexes() []entgo.Index {
	return []entgo.Index{index.Fields("domain", "key", "locale", "form").Unique()}
}

func (TranslationMixin) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{
		Table: TableName,
		Checks: map[string]string{
			"i18n_translation_form": "form IN ('zero', 'one', 'two', 'few', 'many', 'other')",
		},
	}}
}
