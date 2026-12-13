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

// errorFields gathers the non-empty fields and the flags of every
// FieldsError in err's chain
func errorFields(err error) map[string]interface{} {
	fields := map[string]interface{}{}

	for err != nil {
		var fielded FieldsError
		if !errors.As(err, &fielded) {
			break
		}

		for k, v := range fielded.Fields {
			if _, known := fields[k]; !known && v != "" {
				fields[k] = v
			}
		}

		for k, v := range fielded.Flags {
			if _, known := fields[k]; !known {
				fields[k] = v
			}
		}

		err = fielded.Err
	}

	return fields
}
