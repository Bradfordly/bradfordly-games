package agent_test

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	hytalePackage = "/bradfordly-games/packages/hytale"
	hytaleServer  = "/bradfordly-games/servers/hytale"
	madeUpPackage = "/bradfordly-games/packages/made-up"
	madeUpServer  = "/bradfordly-games/servers/made-up"
	madeUpSecrets = "/bradfordly-games/secrets/made-up/"
)

// newSecretHost returns a host that can start both Hytale and madeUpProjection. Every value that
// an admin could want hidden is hunter2.
func newSecretHost(t *testing.T) *host {
	t.Helper()
	h := newHytaleHost(t, `{"v":1,"values":{"password":"hunter2-SECRET"}}`)
	h.parameters[madeUpPackage] = ownedByTest(t, madeUpProjection)
	h.parameters[madeUpServer] = `{"v":1,"values":{"motd":"hunter2-SECRET"}}`
	h.parameters[madeUpSecrets+"rconPassword"] = hunter2
	h.parameters[madeUpSecrets+"licenceKey"] = hunter2
	return h
}

// inputFailures are the ways that prepare's inputs can be wrong. TestNeverLogsAValue also runs them.
var inputFailures = map[string]inputFailure{
	"no record": {id: "hytale", want: "server-invalid",
		change: func(_ *testing.T, h *host) { delete(h.parameters, hytaleServer) }},
	"no projection": {id: "hytale", want: "server-invalid",
		change: func(_ *testing.T, h *host) { delete(h.parameters, hytalePackage) }},
	"a duplicate key in the record":     hytaleRecordFailure(`{"password":"hunter2-SECRET","password":"hunter2-SECRET"}`),
	"a newline in a value":              hytaleRecordFailure(`{"password":"hunter2-SECRET","motd":"a\nb"}`),
	"a newline in a hidden value":       hytaleRecordFailure(`{"password":"hunter2-SECRET\n"}`),
	"a value out of range":              hytaleRecordFailure(`{"password":"hunter2-SECRET","maxPlayers":11}`),
	"a record that isn't complete JSON": hytaleRecordFailure(`{"password":"hunter2-SECRET"`),
	"an id with a path": {id: "../hytale", want: "server-invalid", noRequest: true,
		change: func(*testing.T, *host) {}},
	"an empty id": {id: "", want: "server-invalid", noRequest: true,
		change: func(*testing.T, *host) {}},
	"an id that is too long": {id: strings.Repeat("a", 33), want: "server-invalid", noRequest: true,
		change: func(*testing.T, *host) {}},
	"a number that no float can hold": {id: "made-up", want: "server-invalid",
		change: func(_ *testing.T, h *host) { h.parameters[madeUpServer] = `{"v":1,"values":{"rate":1e400}}` }},

	"a required secret that is unset": {id: "made-up", want: "secret-missing",
		change: func(_ *testing.T, h *host) { delete(h.parameters, madeUpSecrets+"rconPassword") }},
	"a required secret that fails its schema": {id: "made-up", want: "secret-missing",
		change: func(_ *testing.T, h *host) { h.parameters[madeUpSecrets+"rconPassword"] = "hunter2" }},
	"an optional secret that fails its schema": {id: "made-up", want: "secret-missing",
		change: func(_ *testing.T, h *host) { h.parameters[madeUpSecrets+"licenceKey"] = hunter2 + "\nA=B" }},

	"no access": {id: "hytale", want: "prepare-failed",
		change: func(_ *testing.T, h *host) {
			h.ssm.intercept = func(w http.ResponseWriter, _ *http.Request, _ int) bool {
				failSSM(w, http.StatusBadRequest, "AccessDeniedException")
				return true
			}
		}},
	"no region": {id: "hytale", want: "prepare-failed", noRequest: true,
		change: func(t *testing.T, _ *host) { t.Setenv("AWS_REGION", "") }},
	"a projection with a duplicate key": projectionFailure(`"runtime":`, `"runtime": {}, "runtime":`),
	"a projection without a dataOwner":  projectionFailure(`"dataOwner"`, `"owner"`),
	"a projection owned by root":        projectionFailure(fmt.Sprintf(`"uid": %d`, os.Getuid()), `"uid": 0`),
	"a projection in root's group":      projectionFailure(fmt.Sprintf(`"gid": %d`, os.Getgid()), `"gid": 0`),
	"a setting without a target":        projectionFailure(`"target": { "env": "RATE" }`, `"target": {}`),
	"a setting for an unknown file":     projectionFailure(`{ "env": "RATE" }`, `{ "file": "x", "pointer": "/a" }`),
	"a secret for a file":               projectionFailure(`{ "env": "RCON_PASSWORD" }`, `{ "file": "unmanaged", "pointer": "/a" }`),
	`a runtime.env value with \n`:       projectionFailure(`"TRUE"`, `"a\nB=c"`),
	`a runtime.env value with \r`:       projectionFailure(`"TRUE"`, `"a\rb"`),
	"a runtime.env value with NUL":      projectionFailure(`"TRUE"`, `"a\u0000b"`),
}

type inputFailure struct {
	id     string
	change func(t *testing.T, h *host)
	want   string
	// noRequest means that prepare must fail before it calls SSM.
	noRequest bool
}

// hytaleRecordFailure is a record that must give server-invalid.
func hytaleRecordFailure(values string) inputFailure {
	return inputFailure{id: "hytale", want: "server-invalid",
		change: func(_ *testing.T, h *host) { h.parameters[hytaleServer] = `{"v":1,"values":` + values + `}` }}
}

// projectionFailure is a change to madeUpProjection that must give prepare-failed.
func projectionFailure(old, replacement string) inputFailure {
	return inputFailure{id: "made-up", want: "prepare-failed",
		change: func(t *testing.T, h *host) {
			projection := h.parameters[madeUpPackage]
			if strings.Count(projection, old) != 1 {
				t.Fatalf("the projection doesn't have %s once", old)
			}
			h.parameters[madeUpPackage] = strings.Replace(projection, old, replacement, 1)
		}}
}

func TestPrepareReportsInputFailures(t *testing.T) {
	for name, test := range inputFailures {
		t.Run(name, func(t *testing.T) {
			h := newSecretHost(t)
			test.change(t, h)
			h.run(t, "", "prepare", test.id).assertFails(t, test.want)

			if test.noRequest && len(h.ssm.requests) != 0 {
				t.Errorf("SSM got %d requests, want 0", len(h.ssm.requests))
			}
			if _, err := os.Lstat(h.path("/run/bradfordly-games/game.env")); err == nil {
				t.Error("game.env was written")
			}
		})
	}
}

func TestPrepareReadsManySecrets(t *testing.T) {
	h := newHost(t)
	var settings, wantLines []string
	for i := range 11 {
		settings = append(settings, fmt.Sprintf(
			`{"key":"s%d","secret":true,"target":{"env":"S%d"},"schema":{"type":"string","maxLength":9}}`, i, i))
		wantLines = append(wantLines, fmt.Sprintf("S%d=value%d\n", i, i))
		h.parameters[fmt.Sprintf("%ss%d", madeUpSecrets, i)] = fmt.Sprintf("value%d", i)
	}
	h.parameters[madeUpPackage] = fmt.Sprintf(`{"runtime":{"dataOwner":{"uid":%d,"gid":%d}},"settings":[%s]}`,
		os.Getuid(), os.Getgid(), strings.Join(settings, ","))
	h.parameters[madeUpServer] = `{"v":1}`

	h.run(t, "", "prepare", "made-up").assertSucceeds(t)
	h.assertEnvFile(t, strings.Join(wantLines, ""))
}

func TestPrepareIgnoresUnknownNames(t *testing.T) {
	h := newSecretHost(t)
	h.parameters[madeUpServer] = `{"v":1,"values":{"evilKey":"x","LD_PRELOAD":"x"},"secretsSet":["evilKey","../hytale/x"]}`
	h.parameters[madeUpSecrets+"evilKey"] = "x"
	h.run(t, "", "prepare", "made-up").assertSucceeds(t)

	want := []string{madeUpPackage, madeUpSecrets + "licenceKey", madeUpSecrets + "rconPassword", madeUpServer}
	if got := h.ssm.requestedNames(); !slices.Equal(got, want) {
		t.Errorf("SSM was asked for %q, want %q", got, want)
	}
	h.assertEnvFile(t, `EULA=TRUE
SLOTS=4
RATE=1
PVP=false
MOTD=
RCON_PASSWORD=hunter2-SECRET
LICENCE_KEY=hunter2-SECRET
`)
}

func TestPrepareRetriesSSM(t *testing.T) {
	answer500 := func(w http.ResponseWriter) bool {
		failSSM(w, http.StatusInternalServerError, "InternalServerError")
		return true
	}

	t.Run("a server that always fails", func(t *testing.T) {
		h := newSecretHost(t)
		h.ssm.intercept = func(w http.ResponseWriter, _ *http.Request, _ int) bool { return answer500(w) }
		h.run(t, "", "prepare", "hytale").assertFails(t, "prepare-failed")
		if got := len(h.ssm.requests); got != 4 {
			t.Errorf("SSM got %d requests, want 4", got)
		}
	})

	t.Run("a server that fails 3 times", func(t *testing.T) {
		h := newSecretHost(t)
		h.ssm.intercept = func(w http.ResponseWriter, _ *http.Request, n int) bool { return n <= 3 && answer500(w) }
		h.run(t, "", "prepare", "hytale").assertSucceeds(t)
	})

	// This takes 10 s, because that is the limit.
	for name, partial := range map[string]string{
		"a request that hangs":  "",
		"an answer that stalls": `{"Parameters":[`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newSecretHost(t)
			dropped := make(chan time.Duration, 1)
			h.ssm.intercept = func(w http.ResponseWriter, r *http.Request, n int) bool {
				if n > 1 {
					return false
				}
				start := time.Now()
				if partial != "" {
					fmt.Fprint(w, partial)
					w.(http.Flusher).Flush()
				}
				select {
				case <-r.Context().Done():
				case <-time.After(20 * time.Second):
				}
				dropped <- time.Since(start)
				return true
			}
			h.run(t, "", "prepare", "hytale").assertSucceeds(t)
			if got := <-dropped; got < 9*time.Second || got > 12*time.Second {
				t.Errorf("the request was dropped after %v, want 10 s", got)
			}
		})
	}
}
