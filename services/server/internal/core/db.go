package core

import (
	"context"
	"database/sql"
	"errors"
)

var (
	ErrNotFound  = errors.New("resource not found")
	ErrConflict  = errors.New("state conflict")
	ErrInvalid   = errors.New("invalid input")
	ErrForbidden = errors.New("權限不足")
)

type Scanner interface{ Scan(...any) error }

type QueryDB interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type Execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// DBTX accepts a pool or a transaction. The outer service owns the transaction
// and passes the same *sql.Tx to each store that participates in it.
type DBTX interface {
	QueryDB
	Execer
}

var (
	_ DBTX = (*sql.DB)(nil)
	_ DBTX = (*sql.Tx)(nil)
)

func DBError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

type ManagementError string

func (e ManagementError) Error() string { return string(e) }
