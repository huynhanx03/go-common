// Package ent provides storage fields for versioned authorization policies.
package ent

import (
	entgo "entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
)

// RevisionMixin records the committed policy revision. The application owns
// the row key and increments this revision in the policy write transaction.
type RevisionMixin struct{ mixin.Schema }

func (RevisionMixin) Fields() []entgo.Field {
	return []entgo.Field{field.Int64("desired_revision").Min(0).Default(0)}
}
