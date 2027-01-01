//go:build !linux

package agent

import "errors"

// replaceFile needs openat2, which only Linux has. This lets the rest build and run elsewhere.
func replaceFile(_, _ string, _ func([]byte) ([]byte, error)) error {
	return errors.New("write-file runs only on Linux")
}
