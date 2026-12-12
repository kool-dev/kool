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
// output mode; text output prints the error only
type FieldsError struct {
	Err    error
	Fields map[string]string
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
// in JSON output mode
type ErrorFielder interface {
	ErrorFields() map[string]string
}

// ErrorFields returns the fields of the described error
func (e FieldsError) ErrorFields() map[string]string {
	return e.Fields
}

// errorFields gathers the non-empty fields of every error in err's chain that
// carries some (FieldsError, or any ErrorFielder such as an API error); the
// outermost value of a field wins
func errorFields(err error) map[string]string {
	fields := map[string]string{}

	for ; err != nil; err = errors.Unwrap(err) {
		fielder, ok := err.(ErrorFielder)
		if !ok {
			continue
		}

		for k, v := range fielder.ErrorFields() {
			if _, known := fields[k]; !known && v != "" {
				fields[k] = v
			}
		}
	}

	return fields
}
