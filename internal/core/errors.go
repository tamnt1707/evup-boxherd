// Package core holds what the host and client sides share.
package core

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Error is a failure with a stable English code. The text shown to people is
// looked up from the code, so it can be translated.
type Error struct {
	Code string            `json:"code"`
	Args map[string]string `json:"args,omitempty"`
}

func (e *Error) Error() string {
	parts := []string{e.Code}
	keys := make([]string, 0, len(e.Args))
	for k := range e.Args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, k+"="+e.Args[k])
	}
	return strings.Join(parts, " ")
}

// E builds an Error from a code and name/value pairs.
func E(code string, args ...any) *Error {
	e := &Error{Code: code, Args: map[string]string{}}
	for i := 0; i+1 < len(args); i += 2 {
		e.Args[fmt.Sprint(args[i])] = Redact(fmt.Sprint(args[i+1]))
	}
	return e
}

// AsError converts any error into an *Error.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return E("internal", "detail", err.Error())
}

// Exit codes of the CLI.
const (
	ExitOK      = 0
	ExitError   = 1
	ExitUsage   = 2
	ExitJob     = 3
	ExitOffline = 4
	ExitTarget  = 5
	ExitLogin   = 6
)

// ExitCode maps an error to the CLI exit code.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	switch AsError(err).Code {
	case "usage":
		return ExitUsage
	case "job_failed", "job_lost", "job_stopped":
		return ExitJob
	case "offline":
		return ExitOffline
	case "unknown_machine", "unknown_project", "unknown_job", "unknown_tag":
		return ExitTarget
	case "login_required", "token_invalid", "not_signed_in":
		return ExitLogin
	}
	return ExitError
}
