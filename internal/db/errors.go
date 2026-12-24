package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// SQLState extracts the five-character PostgreSQL error code.
func SQLState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// ErrorInfo describes a failure for machine-readable output.
type ErrorInfo struct {
	SQLState string `json:"sqlstate,omitempty"`
	Message  string `json:"message"`
	Severity string `json:"severity,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// ClassifyError extracts structured details from a database or client error.
func ClassifyError(err error) *ErrorInfo {
	if err == nil {
		return nil
	}
	info := &ErrorInfo{Message: err.Error(), Kind: "client"}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		info.SQLState = pgErr.Code
		if !errors.Is(err, ErrUnconfirmed) {
			info.Message = pgErr.Message
		}
		info.Severity = pgErr.Severity
		info.Kind = "server"
		// PostgreSQL reports both statement timeouts and explicit cancellation as 57014. Do not
		// rely on localized message text to distinguish them.
		if pgErr.Code == "57014" {
			info.Kind = "canceled"
		}
		return info
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		info.Kind = "timeout"
	case errors.Is(err, context.Canceled):
		info.Kind = "canceled"
	}
	return info
}

// ErrUnconfirmed means the server may have committed before the client lost
// the response. A rejected statement or a skipped shard is not ambiguous.
var ErrUnconfirmed = errors.New("write outcome unknown")

func dispatchedWriteError(err error) error {
	if err == nil || pgconn.SafeToRetry(err) {
		return err
	}
	var server *pgconn.PgError
	if errors.As(err, &server) && server.Severity == "ERROR" && server.Code != "40003" && server.Code != "08007" {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnconfirmed, err)
}
