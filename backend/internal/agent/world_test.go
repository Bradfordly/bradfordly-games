package agent_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
)

const hytaleWorld = "/srv/games/hytale"

// hostFailure is a problem with the host that must stop prepare. TestNeverLogsAValue also runs them.
type hostFailure struct {
	change     func(t *testing.T, h *host)
	want       string
	wantStderr string
}

var hostFailures = map[string]hostFailure{
	"another volume": {
		func(_ *testing.T, h *host) { h.serial = "vol0def456" },
		"volume-mismatch", "vol0def456"},
	"nothing mounted at /srv": {
		func(_ *testing.T, h *host) { h.serial = "" },
		"prepare-failed", "/srv"},
	"no pin": {
		func(t *testing.T, h *host) { remove(t, h.path("/etc/bradfordly-games/data-volume-id")) },
		"prepare-failed", "data-volume-id"},
	"an empty pin and an empty serial": {
		func(t *testing.T, h *host) {
			h.write(t, "/etc/bradfordly-games/data-volume-id", "\n")
			h.serial = " "
		},
		"prepare-failed", "data-volume-id"},
	"a mount source that isn't a disk": {
		func(_ *testing.T, h *host) { h.source = "/dev/nvme1n1[/sub]" },
		"prepare-failed", "/srv"},
	"a disk without a serial": {
		func(_ *testing.T, h *host) { h.source = "/dev/nvme2n1" },
		"prepare-failed", "nvme2n1"},
}

// worldFailures are the ways that an existing world path can be wrong.
var worldFailures = map[string]hostFailure{
	"a file": {
		func(t *testing.T, h *host) { h.write(t, hytaleWorld, "") },
		"prepare-failed", "not a directory"},
	"a symlink to a directory": {
		func(t *testing.T, h *host) {
			h.mkdir(t, "/srv/games/other", 0o750)
			if err := os.Symlink("other", h.path(hytaleWorld)); err != nil {
				t.Fatal(err)
			}
		},
		"prepare-failed", "not a directory"},
	"a directory of another user": {
		func(t *testing.T, h *host) { h.useOwner(t, os.Getuid()+1, os.Getgid()) },
		"prepare-failed", "owner-mismatch"},
	"a directory of another group": {
		func(t *testing.T, h *host) { h.useOwner(t, os.Getuid(), os.Getgid()+1) },
		"prepare-failed", "owner-mismatch"},
}

// useOwner changes Hytale's dataOwner while a directory of the test's own user exists.
func (h *host) useOwner(t *testing.T, uid, gid int) {
	t.Helper()
	h.mkdir(t, hytaleWorld, 0o750)
	h.parameters[hytalePackage] = withOwner(t, readFile(t, "../../../catalog/hytale.json"), uid, gid)
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func (f hostFailure) check(t *testing.T) *host {
	t.Helper()
	h := newSecretHost(t)
	f.change(t, h)
	got := h.run(t, "", "prepare", "hytale")
	got.assertFails(t, f.want)
	if !strings.Contains(got.stderr, f.wantStderr) {
		t.Errorf("stderr doesn't have %q: %s", f.wantStderr, got.stderr)
	}
	return h
}

func TestPrepareChecksVolumeAndWorldDirectory(t *testing.T) {
	t.Run("creates the world directory", func(t *testing.T) {
		h := newSecretHost(t)
		h.run(t, "", "prepare", "hytale").assertSucceeds(t)
		h.assertMode(t, "/srv/games", os.ModeDir|0o755)
		h.assertMode(t, hytaleWorld, os.ModeDir|0o750)
		assertOwner(t, h.path(hytaleWorld), os.Getuid(), os.Getgid())
	})

	t.Run("keeps an existing world directory", func(t *testing.T) {
		h := newSecretHost(t)
		h.write(t, hytaleWorld+"/world.dat", "a world")
		h.run(t, "", "prepare", "hytale").assertSucceeds(t)
		if got := readFile(t, h.path(hytaleWorld+"/world.dat")); got != "a world" {
			t.Errorf("the world is %q", got)
		}
	})

	for name, failure := range hostFailures {
		t.Run(name, func(t *testing.T) {
			h := failure.check(t)
			if _, err := os.Lstat(h.path("/srv/games")); err == nil {
				t.Error("a directory was created")
			}
		})
	}
	for name, failure := range worldFailures {
		t.Run(name, func(t *testing.T) {
			if h := failure.check(t); len(h.sandboxes) != 0 {
				t.Error("write-file ran")
			}
		})
	}
}

// writerFailure is a write-file that fails and prints on both streams.
var writerFailure = hostFailure{
	func(_ *testing.T, h *host) {
		h.systemdRun = func(_ io.Reader, stdout, stderr io.Writer, _ []string) error {
			fmt.Fprintln(stdout, "from stdout")
			fmt.Fprintln(stderr, "from stderr")
			// This error stands for one that quotes the program's input.
			return errors.New(hunter2)
		}
	},
	"prepare-failed", "from stdout\nfrom stderr\n",
}

func TestPrepareReportsWriterFailure(t *testing.T) {
	writerFailure.check(t)
}
func assertOwner(t *testing.T, path string, uid, gid int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != uid || int(stat.Gid) != gid {
		t.Errorf("%s is owned by %d:%d, want %d:%d", path, stat.Uid, stat.Gid, uid, gid)
	}
}
