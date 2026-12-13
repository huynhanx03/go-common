package ent

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
)

// VersionMixin adds a positive int64 version column initialized to 1.
// Updates increment it automatically. WithExpectedVersion enables an
// optimistic concurrency check for a specific update.
type VersionMixin struct {
	mixin.Schema
}

func (VersionMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Int64(VersionColumnName).
			Min(1).
			Default(1),
	}
}

func (VersionMixin) Hooks() []ent.Hook {
	return []ent.Hook{versionHook()}
}
