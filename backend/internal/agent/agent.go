// Package agent implements the game-agent commands (ADR-0004, "`prepare` and the writer").
//
// No setting value may reach stdout or stderr. The AWS SDK's, the JSON decoder's and the
// validator's own errors can quote one, so nothing here logs or wraps them.
package agent

import (
	"fmt"
	"io"
	"log"
	"path/filepath"
)

// Host is what the commands use of the machine they run on.
type Host struct {
	// Root is put before every host path. It is "/" outside tests.
	Root string
	// Exec runs an external program and waits for it.
	Exec func(stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error
}

func (h Host) path(name string) string { return filepath.Join(h.Root, name) }

// Run runs one game-agent command and returns its exit code. The only thing that it prints on
// stdout is the reason why prepare failed.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, host Host) int {
	logger := log.New(stderr, "", 0)
	switch {
	case len(args) == 2 && args[0] == "prepare":
		if err := prepare(host, logger, args[1]); err != nil {
			logger.Printf("prepare: %v", err)
			fmt.Fprintln(stdout, reasonFor(err))
			return 1
		}
		return 0
	case len(args) == 3 && args[0] == "write-file":
		if err := writeFile(host, logger, stdin, args[1], args[2]); err != nil {
			logger.Printf("write-file %s: %v", args[2], err)
			return 1
		}
		return 0
	default:
		logger.Print("usage: game-agent prepare <id>, or game-agent write-file <world directory> <relative path>")
		return 2
	}
}
