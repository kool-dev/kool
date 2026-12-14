package shell

import (
	"errors"
	"fmt"
)

var ErrUserCancelled = fmt.Errorf("user cancelled the operation")

func IsUserCancelledError(err error) bool {
	return errors.Is(err, ErrUserCancelled)
}

type ErrExitable struct {
	Err  error
	Code int
}

func (e ErrExitable) Error() string {
	return e.Err.Error()
}

// Unwrap returns the error that made the command exit
func (e ErrExitable) Unwrap() error {
	return e.Err
}

// FieldsError carries machine-readable fields about an error (an error
// code, a hint, a docs URL), added to the JSON error object in JSON
// output mode; text output prints the error only. Empty Fields are left
// out; Flags are true/false fields, always added.
type FieldsError struct {
	Err    error
	Fields map[string]string
	Flags  map[string]bool
}

func (e FieldsError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the described error
func (e FieldsError) Unwrap() error {
	return e.Err
}

// ErrorFielder is an error that carries machine-readable fields of its own
// (an API error's code, hint and docs page), added to the JSON error object
// in JSON output mode. Values are JSON values: a string, or a number such as
// an HTTP status.
type ErrorFielder interface {
	ErrorFields() map[string]any
}

// ErrorFields returns the fields and the flags of the described error; a
// field wins over a flag of the same name
func (e FieldsError) ErrorFields() map[string]any {
	fields := make(map[string]any, len(e.Fields)+len(e.Flags))
	for k, v := range e.Flags {
		fields[k] = v
	}
	for k, v := range e.Fields {
		fields[k] = v
	}
	return fields
}

// errorFields gathers the non-empty fields of every error in err's tree that
// carries some (FieldsError, or any ErrorFielder such as an API error),
// following both errors.Unwrap and errors.Join; the outermost value of a
// field wins, then the first joined error's
func errorFields(err error) map[string]any {
	fields := map[string]any{}
	collectErrorFields(err, fields)
	return fields
}

func collectErrorFields(err error, fields map[string]any) {
	if err == nil {
		return
	}

	if fielder, ok := err.(ErrorFielder); ok {
		for k, v := range fielder.ErrorFields() {
			if _, known := fields[k]; known || isEmptyField(v) {
				continue
			}
			fields[k] = v
		}
	}

	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, inner := range wrapped.Unwrap() {
			collectErrorFields(inner, fields)
		}
	case interface{ Unwrap() error }:
		collectErrorFields(wrapped.Unwrap(), fields)
	}
}

// isEmptyField tells whether a field value carries nothing: nil, an empty
// string or a zero number
func isEmptyField(v any) bool {
	switch value := v.(type) {
	case nil:
		return true
	case string:
		return value == ""
	case int:
		return value == 0
	}
	return false
}
