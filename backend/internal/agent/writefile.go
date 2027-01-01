package agent

import (
	"bytes"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log"
)

const (
	maxFileBytes = 1 << 20
	maxLevels    = 64
)

// writeFile merges the patch on stdin into one managed file. prepare runs it as the game's user
// in a sandbox, but it trusts nothing in the world directory either way.
func writeFile(host Host, logger *log.Logger, stdin io.Reader, worldDir, file string) error {
	var patch []patchEntry
	if err := jsonv2.UnmarshalRead(stdin, &patch); err != nil {
		return errors.New("the patch on stdin is not valid")
	}
	var overridden []string
	err := replaceFile(host.path(worldDir), file, func(existing []byte) ([]byte, error) {
		if err := checkFile(existing); err != nil {
			return nil, err
		}
		merged, keys, err := mergePatch(existing, patch)
		if err != nil {
			return nil, err
		}
		if err := checkFile(merged); err != nil {
			return nil, fmt.Errorf("after the merge, %w", err)
		}
		overridden = keys
		return merged, nil
	})
	if err != nil {
		return err
	}
	for _, key := range overridden {
		logger.Printf("override %s %s", file, key)
	}
	return nil
}

// checkFile checks that a managed file is one JSON object without duplicate keys, within the
// limits. The merged file must pass too, or the next start couldn't read it.
func checkFile(data []byte) error {
	if len(data) > maxFileBytes {
		return fmt.Errorf("the file is over %d bytes", maxFileBytes)
	}
	object := jsontext.Value(data)
	if object.Kind() != jsontext.KindBeginObject || !object.IsValid() {
		return errNotObject
	}
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		if _, err := decoder.ReadToken(); err != nil {
			return nil // The object is valid, so this is its end.
		}
		if decoder.StackDepth() > maxLevels {
			return fmt.Errorf("the file is nested deeper than %d levels", maxLevels)
		}
	}
}
