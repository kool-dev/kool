// Package privatedir creates and verifies directories holding local secrets.
package privatedir

import (
	"errors"
	"fmt"
	"os"
)

func Check(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || !owned(path, st) {
		return fmt.Errorf("unsafe private directory: %s", path)
	}
	return nil
}

func Ensure(path string) error {
	if err := Create(path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return Check(path)
}
