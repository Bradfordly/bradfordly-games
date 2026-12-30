// Command game-agent runs on the game host (ADR-0004, "`prepare` and the writer").
//
//	game-agent prepare <id>
//
// turns a server's stored settings into /run/bradfordly-games/game.env and its managed files. The
// launcher runs it as root before each start. If it fails, it prints one reason on stdout.
//
// prepare needs AWS_REGION, which has no default. Its credentials come from the instance role,
// through the AWS SDK's default chain.
//
//	game-agent write-file <world directory> <relative path>
//
// merges the managed keys on stdin into one JSON file. prepare runs it in a sandbox. Linux only.
package main

import (
	"io"
	"os"
	"os/exec"

	"github.com/Bradfordly/bradfordly-games/backend/internal/agent"
)

// SIGTERM keeps its default of ending the process at once. That is safe, because every file is
// replaced by a rename, and it lets the launcher's timeout stop a command that hangs.
func main() {
	os.Exit(agent.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, agent.Host{Root: "/", Exec: run}))
}

func run(stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	command := exec.Command(name, args...)
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, stderr
	return command.Run()
}
