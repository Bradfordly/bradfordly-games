package agent_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Bradfordly/bradfordly-games/backend/internal/agent"
)

// hunter2 stands for a value that no output may show. Every call to host.run checks for it.
const hunter2 = "hunter2-SECRET"

// host is a fake host: a root directory, a fake SSM and fake external programs.
type host struct {
	root       string
	parameters map[string]string // What SSM holds, by name.
	ssm        *fakeSSM

	source string // What findmnt says is mounted at /srv.
	serial string // The serial of the disk nvme1n1. Empty means that nothing is mounted.
	// systemdRun handles each systemd-run. By default it only succeeds.
	systemdRun func(stdin io.Reader, stdout, stderr io.Writer, args []string) error
	sandboxes  []sandbox
}

// sandbox is one call to systemd-run.
type sandbox struct {
	args  []string
	stdin string
}

// newHost returns a host whose data volume matches the pin and whose SSM holds nothing.
func newHost(t *testing.T) *host {
	t.Helper()
	h := &host{root: t.TempDir(), parameters: map[string]string{}, source: "/dev/nvme1n1", serial: "vol0abc123"}
	h.ssm = startSSM(t)
	h.ssm.parameters = h.parameters
	h.write(t, "/etc/bradfordly-games/data-volume-id", "vol-0abc123\n")
	h.mkdir(t, "/run/bradfordly-games", 0o700)
	h.mkdir(t, "/srv", 0o755)
	return h
}

// newHytaleHost returns a host that can start Hytale with the given record.
func newHytaleHost(t *testing.T, record string) *host {
	t.Helper()
	h := newHost(t)
	h.parameters["/bradfordly-games/packages/hytale"] = ownedByTest(t, readFile(t, "../../../catalog/hytale.json"))
	h.parameters["/bradfordly-games/servers/hytale"] = record
	return h
}

// ownedByTest sets a projection's dataOwner to the user who runs the test, who can't chown.
func ownedByTest(t *testing.T, projection string) string {
	t.Helper()
	return withOwner(t, projection, os.Getuid(), os.Getgid())
}

func withOwner(t *testing.T, projection string, uid, gid int) string {
	t.Helper()
	const hytaleOwner = `"dataOwner": { "uid": 1001, "gid": 1001 }`
	if strings.Count(projection, hytaleOwner) != 1 {
		t.Fatalf("the projection doesn't have %s", hytaleOwner)
	}
	return strings.Replace(projection, hytaleOwner, fmt.Sprintf(`"dataOwner": { "uid": %d, "gid": %d }`, uid, gid), 1)
}

func (h *host) path(name string) string { return filepath.Join(h.root, name) }

func (h *host) mkdir(t *testing.T, name string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(h.path(name), mode); err != nil {
		t.Fatal(err)
	}
}

func (h *host) write(t *testing.T, name, content string) {
	t.Helper()
	h.mkdir(t, filepath.Dir(name), 0o755)
	if err := os.WriteFile(h.path(name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

type result struct {
	code           int
	stdout, stderr string
}

// run runs one game-agent command.
func (h *host) run(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := agent.Run(args, strings.NewReader(stdin), &stdout, &stderr, agent.Host{Root: h.root, Exec: h.exec})
	got := result{code, stdout.String(), stderr.String()}
	if strings.Contains(got.stdout+got.stderr, "hunter2") {
		t.Errorf("the output reveals a value:\nstdout: %s\nstderr: %s", got.stdout, got.stderr)
	}
	return got
}

// assertFails checks that a command failed and printed only want, a reason token or nothing.
func (r result) assertFails(t *testing.T, want string) {
	t.Helper()
	if want != "" {
		want += "\n"
	}
	if r.code == 0 || r.stdout != want {
		t.Errorf("got exit code %d and stdout %q, want a failure and %q\nstderr: %s", r.code, r.stdout, want, r.stderr)
	}
}

func (r result) assertSucceeds(t *testing.T) {
	t.Helper()
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("got exit code %d and stdout %q, want 0 and nothing\nstderr: %s", r.code, r.stdout, r.stderr)
	}
}

// exec stands in for the external programs.
func (h *host) exec(stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	switch name {
	case "findmnt":
		if !slices.Equal(args, []string{"-no", "SOURCE", "/srv"}) {
			return fmt.Errorf("unexpected findmnt %q", args)
		}
		if h.serial == "" {
			return fmt.Errorf("/srv is not mounted")
		}
		// Linux pads the serial.
		serialFile := h.path("/sys/block/nvme1n1/device/serial")
		if err := os.MkdirAll(filepath.Dir(serialFile), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(serialFile, []byte(h.serial+"  \n"), 0o600); err != nil {
			return err
		}
		_, err := fmt.Fprintln(stdout, h.source)
		return err
	case "systemd-run":
		patch, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		h.sandboxes = append(h.sandboxes, sandbox{args, string(patch)})
		if h.systemdRun == nil {
			return nil
		}
		return h.systemdRun(bytes.NewReader(patch), stdout, stderr, args)
	default:
		return fmt.Errorf("unexpected program %s", name)
	}
}

// fakeSSM answers GetParameters like Parameter Store does.
type fakeSSM struct {
	parameters map[string]string
	// intercept may answer a request itself, and returns whether it did. n counts from 1.
	intercept func(w http.ResponseWriter, r *http.Request, n int) bool

	mu       sync.Mutex
	requests [][]string // The names in each request.
}

// startSSM starts a fake SSM and points the SDK at it, with fake credentials.
func startSSM(t *testing.T) *fakeSSM {
	t.Helper()
	fake := &fakeSSM{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	for name, value := range map[string]string{
		"AWS_ENDPOINT_URL_SSM":        server.URL,
		"AWS_REGION":                  "us-east-1",
		"AWS_ACCESS_KEY_ID":           "fake",
		"AWS_SECRET_ACCESS_KEY":       "fake",
		"AWS_CONFIG_FILE":             os.DevNull,
		"AWS_SHARED_CREDENTIALS_FILE": os.DevNull,
	} {
		t.Setenv(name, value)
	}
	return fake
}

func (f *fakeSSM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Names          []string
		WithDecryption bool
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		panic(err)
	}
	f.mu.Lock()
	f.requests = append(f.requests, request.Names)
	n := len(f.requests)
	f.mu.Unlock()

	if f.intercept != nil && f.intercept(w, r, n) {
		return
	}
	if target := r.Header.Get("X-Amz-Target"); target != "AmazonSSM.GetParameters" {
		failSSM(w, http.StatusBadRequest, "UnexpectedOperation")
		return
	}
	if len(request.Names) == 0 || len(request.Names) > 10 {
		failSSM(w, http.StatusBadRequest, "ValidationException")
		return
	}
	type parameter struct{ Name, Value string }
	response := struct {
		Parameters        []parameter
		InvalidParameters []string
	}{[]parameter{}, []string{}}
	for _, name := range request.Names {
		value, ok := f.parameters[name]
		switch {
		case !ok:
			response.InvalidParameters = append(response.InvalidParameters, name)
		case !request.WithDecryption:
			response.Parameters = append(response.Parameters, parameter{name, "ENCRYPTED"})
		default:
			response.Parameters = append(response.Parameters, parameter{name, value})
		}
	}
	slices.Reverse(response.Parameters) // SSM doesn't promise an order.
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		panic(err)
	}
}

// failSSM answers with an error whose message holds a value, as an echoed request might.
func failSSM(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"__type":%q,"message":%q}`, code, hunter2)
}

// requestedNames returns every name that was requested, sorted.
func (f *fakeSSM) requestedNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := map[string]bool{}
	for _, request := range f.requests {
		for _, name := range request {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
