// Package domain holds the tracker's rules. It does no I/O.
package domain

import (
	"errors"
	"fmt"
)

// Kind says what went wrong, so an adapter can pick a status code.
type Kind int

const (
	Invalid Kind = iota + 1
	NotFound
	Conflict
	Stale
	Forbidden
	Unauthenticated
	// Void is a proposal whose fields changed after it was made.
	Void
	// Busy is a request given up because it waited too long on another.
	Busy
)

// Error is a refusal a person can read. Message is a sentence that says what
// to do next; Field names the input at fault, when there is one.
type Error struct {
	Kind    Kind
	Field   string
	Message string
	// Applied is set on the refusal of a proposal that was already written.
	Applied *Applied
}

// Applied says what a proposal wrote when it was applied, and who approved.
type Applied struct {
	Issue string // the issue's key
	By    string // the approver's name in the workspace
}

func (e *Error) Error() string { return e.Message }

func Invalidf(field, format string, args ...any) *Error {
	return &Error{Kind: Invalid, Field: field, Message: fmt.Sprintf(format, args...)}
}

func NotFoundf(format string, args ...any) *Error {
	return &Error{Kind: NotFound, Message: fmt.Sprintf(format, args...)}
}

func Conflictf(field, format string, args ...any) *Error {
	return &Error{Kind: Conflict, Field: field, Message: fmt.Sprintf(format, args...)}
}

func Busyf(format string, args ...any) *Error {
	return &Error{Kind: Busy, Message: fmt.Sprintf(format, args...)}
}

func Forbiddenf(format string, args ...any) *Error {
	return &Error{Kind: Forbidden, Message: fmt.Sprintf(format, args...)}
}

// IsKind reports whether err is a refusal of the given kind.
func IsKind(err error, kind Kind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == kind
}
