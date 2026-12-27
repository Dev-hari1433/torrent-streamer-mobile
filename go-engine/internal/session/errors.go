package session

import "fmt"

// Code is a stable error code from CONTRACTS section 1.6.
type Code string

const (
	BadInput      Code = "E_BAD_INPUT"
	Busy          Code = "E_BUSY"
	Closed        Code = "E_CLOSED"
	NoSession     Code = "E_NO_SESSION"
	BadState      Code = "E_BAD_STATE"
	MetaTimeout   Code = "E_META_TIMEOUT"
	MetaMismatch  Code = "E_META_MISMATCH"
	MetaTooLarge  Code = "E_META_TOO_LARGE"
	NoVideo       Code = "E_NO_VIDEO"
	PieceTooLarge Code = "E_PIECE_TOO_LARGE"
	NoMemory      Code = "E_NO_MEMORY"
	NoSpace       Code = "E_NO_SPACE"
	Bind          Code = "E_BIND"
	StopTimeout   Code = "E_STOP_TIMEOUT"
	Internal      Code = "E_INTERNAL"
)

// Error carries a code across the gomobile boundary, which keeps only the message.
type Error struct {
	Code   Code
	Detail string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Detail }

// Errorf builds an Error.
func Errorf(c Code, format string, args ...any) *Error {
	return &Error{c, fmt.Sprintf(format, args...)}
}
