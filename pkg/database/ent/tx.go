package ent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/huynhanx03/go-common/pkg/common/tx"
)

var (
	ErrInvalidTransaction  = errors.New("ent: invalid transaction contract")
	ErrTransactionRequired = errors.New("ent: transaction required")
	ErrTransactionClosed   = errors.New("ent: transaction scope closed")
)

var _ tx.Manager = (*TxManager[Tx])(nil)

// TransactionPanicError preserves a rollback failure when a callback panics
// without rendering the recovered value in Error().
type TransactionPanicError struct {
	Recovered   any
	RollbackErr error
}

func (*TransactionPanicError) Error() string {
	return "ent: transaction callback panicked and rollback failed"
}

func (err *TransactionPanicError) Unwrap() error {
	if err == nil {
		return nil
	}
	return err.RollbackErr
}

// Tx is the behavior WithTx needs from a generated *ent.Tx.
type Tx interface {
	Commit() error
	Rollback() error
}

// WithTx runs fn inside a transaction: commit on success, rollback on error,
// rollback and re-panic on panic. begin is usually the generated client's Tx
// method:
//
//	err := ent.WithTx(ctx, client.Tx, func(t *gen.Tx) error {
//		if _, err := t.User.Create().Save(ctx); err != nil {
//			return err
//		}
//		return t.Wallet.UpdateOneID(id).AddBalance(-10).Exec(ctx)
//	})
func WithTx[T Tx](ctx context.Context, begin func(context.Context) (T, error), fn func(T) error) error {
	if ctx == nil || begin == nil || fn == nil {
		return ErrInvalidTransaction
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	t, err := begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	if nilTransaction(t) {
		return ErrInvalidTransaction
	}
	defer func() {
		if v := recover(); v != nil {
			if rollbackErr := t.Rollback(); rollbackErr != nil {
				panic(&TransactionPanicError{
					Recovered:   v,
					RollbackErr: rollbackErr,
				})
			}
			panic(v)
		}
	}()
	if err := fn(t); err != nil {
		if rerr := t.Rollback(); rerr != nil {
			return errors.Join(
				err,
				fmt.Errorf("rollback transaction: %w", rerr),
			)
		}
		return err
	}
	if err := t.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func nilTransaction[T Tx](transaction T) bool {
	value := reflect.ValueOf(transaction)
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map,
		reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// TxManager adapts a generated Ent client to the shared tx.Manager interface.
// It also exposes the active typed transaction to infrastructure adapters.
// Keep one manager per database client and share it with the repositories and
// services that must participate in the same transaction.
type TxManager[T Tx] struct {
	begin  func(context.Context) (T, error)
	inject func(context.Context, T) context.Context
}

// NewTxManager adapts a generated Ent client to a reusable transaction
// manager. inject stores the transactional client in the context so
// repositories resolve it instead of the root client:
//
//	manager := ent.NewTxManager(client.Tx, func(ctx context.Context, t *gen.Tx) context.Context {
//		return gen.NewTxContext(ctx, t)
//	})
func NewTxManager[T Tx](
	begin func(context.Context) (T, error),
	inject func(context.Context, T) context.Context,
) *TxManager[T] {
	return &TxManager[T]{begin: begin, inject: inject}
}

// DoInTx executes fn in a transaction, joining an active transaction created
// by this same manager. A context from another manager starts an independent
// transaction.
func (manager *TxManager[T]) DoInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if manager == nil || fn == nil {
		return ErrInvalidTransaction
	}
	return manager.DoInTxWith(ctx, manager.begin, func(transactionContext context.Context, _ T) error {
		return fn(transactionContext)
	})
}

// DoInTxWith executes fn with both the transaction context and typed Ent
// transaction. A non-nil begin overrides the default begin function only when
// this call owns the outer transaction. Nested calls join the existing
// transaction and ignore begin; no savepoint is created.
func (manager *TxManager[T]) DoInTxWith(
	ctx context.Context,
	begin func(context.Context) (T, error),
	fn func(context.Context, T) error,
) error {
	if manager == nil || ctx == nil || manager.inject == nil || fn == nil {
		return ErrInvalidTransaction
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if current, ok := ctx.Value(manager).(*txScope[T]); ok {
		if current == nil || !current.active.Load() {
			return ErrTransactionClosed
		}
		return fn(ctx, current.transaction)
	}
	if begin == nil {
		begin = manager.begin
	}
	if begin == nil {
		return ErrInvalidTransaction
	}
	return WithTx(ctx, begin, func(transaction T) error {
		transactionContext := manager.inject(ctx, transaction)
		if transactionContext == nil {
			return ErrInvalidTransaction
		}
		scope := &txScope[T]{transaction: transaction}
		scope.active.Store(true)
		defer scope.active.Store(false)
		transactionContext = context.WithValue(transactionContext, manager, scope)
		return fn(transactionContext, transaction)
	})
}

// Transaction resolves the active transaction owned by this manager.
// It returns ErrTransactionRequired when ctx is outside the manager's scope
// and ErrTransactionClosed when ctx retained a scope after its callback ended.
func (manager *TxManager[T]) Transaction(ctx context.Context) (T, error) {
	var zero T
	if manager == nil || ctx == nil {
		return zero, ErrInvalidTransaction
	}
	scope, ok := ctx.Value(manager).(*txScope[T])
	if !ok {
		return zero, ErrTransactionRequired
	}
	if scope == nil || !scope.active.Load() {
		return zero, ErrTransactionClosed
	}
	return scope.transaction, nil
}

type txScope[T Tx] struct {
	transaction T
	active      atomic.Bool
}
