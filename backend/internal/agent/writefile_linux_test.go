package agent_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	configPath = hytaleWorld + "/Server/config.json"
	otherWorld = "/srv/games/other"
	hostFile   = "/etc/host.json"

	maxPlayersPatch = `[{"key":"maxPlayers","pointer":"/MaxPlayers","value":8}]`
	gameModePatch   = `[{"key":"gameMode","pointer":"/Defaults/GameMode","value":"Adventure"}]`
	validConfig     = `{"MaxPlayers":20,"Password":"hunter2-SECRET"}`
	mebibyte        = 1 << 20
)

// newWorldHost returns a host with two world directories, and a file outside them. Every file
// holds hunter2.
func newWorldHost(t *testing.T) *host {
	t.Helper()
	h := newHost(t)
	h.mkdir(t, hytaleWorld, 0o750)
	h.write(t, otherWorld+"/Server/config.json", validConfig)
	h.write(t, hostFile, validConfig)
	return h
}

func (h *host) writeFile(t *testing.T, patch string) result {
	t.Helper()
	return h.run(t, patch, "write-file", hytaleWorld, "Server/config.json")
}

// nested returns a JSON object with this many levels, itself included.
func nested(levels int) string {
	return `{"Password":"hunter2-SECRET","a":` + strings.Repeat("[", levels-1) + strings.Repeat("]", levels-1) + `}`
}

// padded returns a JSON object of exactly this many bytes, without a managed key.
func padded(size int) string {
	const start, end = `{"Password":"hunter2-SECRET","a":"`, `"}`
	return start + strings.Repeat("x", size-len(start)-len(end)) + end
}

func TestWriteFileRefusesUnsafeFiles(t *testing.T) {
	content := func(config string) func(*testing.T, *host) {
		return func(t *testing.T, h *host) { h.write(t, configPath, config) }
	}
	symlink := func(target, name string) func(*testing.T, *host) {
		return func(t *testing.T, h *host) {
			h.mkdir(t, filepath.Dir(name), 0o750)
			if strings.HasPrefix(target, "/") {
				target = h.path(target)
			}
			check(t, os.Symlink(target, h.path(name)))
		}
	}
	tests := map[string]struct {
		plant func(t *testing.T, h *host)
		patch string
	}{
		"a symlink to a host file":         {symlink(hostFile, configPath), maxPlayersPatch},
		"a symlink into another world":     {symlink("../../other/Server/config.json", configPath), maxPlayersPatch},
		"a symlink to nothing":             {symlink("missing.json", configPath), maxPlayersPatch},
		"Server as a symlink to elsewhere": {symlink(otherWorld+"/Server", hytaleWorld+"/Server"), maxPlayersPatch},
		"Server as a file":                 {func(t *testing.T, h *host) { h.write(t, hytaleWorld+"/Server", "") }, maxPlayersPatch},
		"a hard link": {func(t *testing.T, h *host) {
			h.mkdir(t, filepath.Dir(configPath), 0o750)
			check(t, os.Link(h.path(hostFile), h.path(configPath)))
		}, maxPlayersPatch},
		"a FIFO": {func(t *testing.T, h *host) {
			h.mkdir(t, filepath.Dir(configPath), 0o750)
			check(t, syscall.Mkfifo(h.path(configPath), 0o600))
		}, maxPlayersPatch},
		"a FIFO that holds a valid file": {func(t *testing.T, h *host) {
			h.mkdir(t, filepath.Dir(configPath), 0o750)
			check(t, syscall.Mkfifo(h.path(configPath), 0o600))
			fifo, err := os.OpenFile(h.path(configPath), os.O_RDWR, 0)
			check(t, err)
			t.Cleanup(func() { fifo.Close() })
			_, err = fifo.WriteString(validConfig)
			check(t, err)
		}, maxPlayersPatch},
		"a directory":                    {func(t *testing.T, h *host) { h.mkdir(t, configPath, 0o750) }, maxPlayersPatch},
		"1,048,577 bytes":                {content(padded(mebibyte + 1)), maxPlayersPatch},
		"a merged file over 1 MiB":       {content(padded(mebibyte)), maxPlayersPatch},
		"65 levels":                      {content(nested(65)), maxPlayersPatch},
		"a merged file of 65 levels":     {content(validConfig), deepPatch(65)},
		"malformed JSON":                 {content(`{"Password":"hunter2-SECRET",}`), maxPlayersPatch},
		"JSON that stops early":          {content(`{"Password":"hunter2-SECRET"`), maxPlayersPatch},
		"data after the JSON":            {content(validConfig + ` "hunter2-SECRET"`), maxPlayersPatch},
		"an empty file":                  {content(``), maxPlayersPatch},
		"an array":                       {content(`["hunter2-SECRET"]`), maxPlayersPatch},
		"a duplicate key":                {content(`{"Password":"hunter2-SECRET","Password":"hunter2-SECRET"}`), maxPlayersPatch},
		"a duplicate key that is nested": {content(`{"a":[{"hunter2":1,"hunter2":2}]}`), maxPlayersPatch},
		"a duplicate key, escaped":       {content(`{"hunter2":1,"\u0068unter2":2}`), maxPlayersPatch},
		"Defaults as a number":           {content(`{"Defaults":3,"Password":"hunter2-SECRET"}`), gameModePatch},
		"Defaults as a string":           {content(`{"Defaults":"hunter2-SECRET"}`), gameModePatch},
		"a patch that isn't JSON":        {content(validConfig), `[{"key":"password","value":"hunter2-SECRET"`},
		"a patch without a pointer":      {content(validConfig), `[{"key":"password","value":"hunter2-SECRET"}]`},
		"no Server directory and an unusable patch": {func(*testing.T, *host) {},
			`[{"key":"a","pointer":"/A","value":1},{"key":"b","pointer":"/A/B","value":1}]`},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			h := newWorldHost(t)
			test.plant(t, h)
			before := h.snapshot(t)

			done := make(chan result, 1)
			go func() { done <- h.writeFile(t, test.patch) }()
			select {
			case got := <-done:
				got.assertFails(t, "")
			case <-time.After(time.Second):
				t.Fatal("write-file still runs after 1 s")
			}
			h.assertUnchanged(t, before)
		})
	}

	t.Run("a path that leaves the world directory", func(t *testing.T) {
		h := newWorldHost(t)
		before := h.snapshot(t)
		for _, path := range []string{"../other/Server/config.json", h.path(hostFile), "/x.json", "..", "."} {
			h.run(t, maxPlayersPatch, "write-file", hytaleWorld, path).assertFails(t, "")
		}
		h.assertUnchanged(t, before)
	})

	t.Run("a world directory that is a symlink", func(t *testing.T) {
		h := newWorldHost(t)
		remove(t, h.path(hytaleWorld))
		check(t, os.Symlink("other", h.path(hytaleWorld)))
		before := h.snapshot(t)
		h.writeFile(t, maxPlayersPatch).assertFails(t, "")
		h.assertUnchanged(t, before)
	})
}

// deepPatch sets a value in the innermost of this many nested objects.
func deepPatch(levels int) string {
	return fmt.Sprintf(`[{"key":"deep","pointer":%q,"value":1}]`, strings.Repeat("/a", levels))
}

func TestWriteFileAcceptsFilesAtTheLimits(t *testing.T) {
	tests := map[string]struct{ config, patch string }{
		"64 levels":              {nested(64), maxPlayersPatch},
		"a patch with 64 levels": {validConfig, deepPatch(64)},
		"1 MiB":                  {spaced(mebibyte), maxPlayersPatch},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			h := newWorldHost(t)
			h.write(t, configPath, test.config)
			h.writeFile(t, test.patch).assertSucceeds(t)
			// The writer must be able to read its own file at the next start.
			h.writeFile(t, test.patch).assertSucceeds(t)
		})
	}
}

// spaced returns a small JSON object, with spaces up to this many bytes.
func spaced(size int) string { return validConfig + strings.Repeat(" ", size-len(validConfig)) }

// An earlier write-file that was killed, or a game, can leave anything at the temp file's name.
func TestWriteFileReplacesALeftoverTempFile(t *testing.T) {
	h := newWorldHost(t)
	h.write(t, configPath, validConfig)
	check(t, os.Symlink(h.path(hostFile), h.path(hytaleWorld+"/Server/.game-agent.tmp")))
	h.writeFile(t, maxPlayersPatch).assertSucceeds(t)

	if got := readFile(t, h.path(hostFile)); got != validConfig {
		t.Errorf("the host file is %s", got)
	}
	entries, err := os.ReadDir(h.path(hytaleWorld + "/Server"))
	check(t, err)
	if len(entries) != 1 {
		t.Errorf("Server/ holds %v, want only config.json", entries)
	}
}

func TestWriteFileLogsOverrides(t *testing.T) {
	const patch = `[{"key":"maxPlayers","pointer":"/MaxPlayers","value":8},` +
		`{"key":"password","pointer":"/Password","value":"hunter2-SECRET"},` +
		`{"key":"gameMode","pointer":"/Defaults/GameMode","value":"Adventure"}]`
	tests := map[string]struct{ config, want string }{
		"a changed number":        {`{"MaxPlayers":20,"Password":"hunter2-SECRET"}`, "override Server/config.json maxPlayers\n"},
		"a changed hidden value":  {`{"MaxPlayers":8,"Password":"hunter2-OLD"}`, "override Server/config.json password\n"},
		"a changed nested value":  {`{"Defaults":{"GameMode":"hunter2"}}`, "override Server/config.json gameMode\n"},
		"a value of another type": {`{"MaxPlayers":{"hunter2":1}}`, "override Server/config.json maxPlayers\n"},
		"the same values":         {`{"MaxPlayers":8.0,"Password":"\u0068unter2-SECRET","Defaults":{"GameMode":"Adventure"}}`, ""},
		"only new keys":           {`{}`, ""},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			h := newWorldHost(t)
			h.write(t, configPath, test.config)
			got := h.writeFile(t, patch)
			got.assertSucceeds(t)
			if got.stderr != test.want {
				t.Errorf("stderr is %q, want %q", got.stderr, test.want)
			}
		})
	}
}

// snapshot describes every path on the host, without opening anything but regular files.
func (h *host) snapshot(t *testing.T) map[string]string {
	t.Helper()
	paths := map[string]string{}
	check(t, filepath.WalkDir(h.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		description := fmt.Sprint(info.Mode(), info.ModTime(), info.Sys().(*syscall.Stat_t).Ino)
		switch {
		case info.Mode().IsRegular():
			description += readFile(t, path)
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			description += target
		}
		paths[path] = description
		return nil
	}))
	return paths
}

func (h *host) assertUnchanged(t *testing.T, before map[string]string) {
	t.Helper()
	after := h.snapshot(t)
	paths := maps.Clone(before)
	maps.Copy(paths, after)
	for path := range paths {
		if before[path] != after[path] {
			t.Errorf("%s changed", path)
		}
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
