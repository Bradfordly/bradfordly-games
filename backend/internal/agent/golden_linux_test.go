package agent_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Bradfordly/bradfordly-games/backend/internal/agent"
)

// runSandboxed runs the command that systemd-run would, in this process and without a sandbox.
func (h *host) runSandboxed(stdin io.Reader, stdout, stderr io.Writer, args []string) error {
	command := args[slices.Index(args, "/usr/local/lib/bradfordly-games/game-agent")+1:]
	if code := agent.Run(command, stdin, stdout, stderr, agent.Host{Root: h.root, Exec: h.exec}); code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}

// A package with managed files needs a test like this one. Write its golden files by hand.
func TestHytaleConfigGolden(t *testing.T) {
	tests := map[string]struct{ existing, golden string }{
		"an existing file": {
			`{"Version":4,"Seed":9007199254740993,"Rate":1.50,"MaxPlayers":20,"Defaults":{"World":"x"},"Mods":{"b":1,"a":2}}`,
			"merged.golden.json",
		},
		"no Server directory": {"", "created.golden.json"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			h := newHytaleHost(t, `{"v":1,"values":{"maxPlayers":8}}`)
			h.systemdRun = h.runSandboxed
			const config = hytaleWorld + "/Server/config.json"
			if test.existing != "" {
				h.write(t, config, test.existing)
			}
			h.run(t, "", "prepare", "hytale").assertSucceeds(t)

			want := readFile(t, filepath.Join("testdata/hytale", test.golden))
			if got := readFile(t, h.path(config)); got != want {
				t.Errorf("config.json is\n%s\nwant\n%s", got, want)
			}
			h.assertMode(t, config, 0o600)
			if test.existing == "" {
				h.assertMode(t, hytaleWorld+"/Server", os.ModeDir|0o750)
			}
		})
	}
}
