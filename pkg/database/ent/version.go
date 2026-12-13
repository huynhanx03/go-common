package ent

import (
	"context"
	"errors"

	entgo "entgo.io/ent"
	"entgo.io/ent/dialect/sql"
)

var (
	// ErrInvalidExpectedVersion indicates that a compare-and-swap version is not positive.
	ErrInvalidExpectedVersion = errors.New("ent: expected version must be positive")
	// ErrManualVersionMutation indicates that an update tried to write a version directly.
	ErrManualVersionMutation = errors.New("ent: version is managed by VersionMixin")
	// ErrVersionGuardUnsupported indicates that a mutation cannot apply a version predicate.
	ErrVersionGuardUnsupported = errors.New("ent: mutation does not support expected versions")
	// ErrVersionConflict indicates that an update matched no rows at the expected version.
	ErrVersionConflict = errors.New("ent: version conflict")
)

type expectedVersionContextKey struct{}

// WithExpectedVersion makes an Ent update compare the current version with
// expectedVersion before applying it. VersionMixin increments the version in
// the same SQL UPDATE, so concurrent writers cannot both succeed.
//
// The context should be passed only to the update that uses this expectation.
func WithExpectedVersion(ctx context.Context, expectedVersion int64) context.Context {
	if ctx == nil {
		return nil
	}
	return context.WithValue(ctx, expectedVersionContextKey{}, expectedVersion)
}

func versionHook() entgo.Hook {
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, mutation entgo.Mutation) (entgo.Value, error) {
			if !mutation.Op().Is(entgo.OpUpdate | entgo.OpUpdateOne) {
				return next.Mutate(ctx, mutation)
			}

			expectedVersion, checkVersion := expectedVersionFromContext(ctx)
			if checkVersion && expectedVersion < 1 {
				return nil, ErrInvalidExpectedVersion
			}

			_, versionSet := mutation.Field(VersionColumnName)
			_, versionAdded := mutation.AddedField(VersionColumnName)
			if versionSet || versionAdded {
				return nil, ErrManualVersionMutation
			}

			if checkVersion {
				where, ok := mutation.(interface {
					WhereP(...func(*sql.Selector))
				})
				if !ok {
					return nil, ErrVersionGuardUnsupported
				}
				where.WhereP(sql.FieldEQ(VersionColumnName, expectedVersion))
			}

			if err := mutation.AddField(VersionColumnName, int64(1)); err != nil {
				return nil, err
			}

			value, err := next.Mutate(ctx, mutation)
			if err != nil {
				return value, err
			}
			if checkVersion {
				if affected, ok := value.(int); ok && affected == 0 {
					return nil, ErrVersionConflict
				}
			}
			return value, nil
		})
	}
}

func expectedVersionFromContext(ctx context.Context) (int64, bool) {
	if ctx == nil {
		return 0, false
	}
	version, ok := ctx.Value(expectedVersionContextKey{}).(int64)
	return version, ok
}
