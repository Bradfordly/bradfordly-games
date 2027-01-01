package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Bradfordly/bradfordly-games/backend/internal/catalog"
)

const (
	parameterPrefix = "/bradfordly-games/"
	binaryPath      = "/usr/local/lib/bradfordly-games/game-agent"
	envFilePath     = "/run/bradfordly-games/game.env"
)

// A reason tells the launcher why prepare failed. The launcher accepts only these.
type reason string

const (
	serverInvalid  reason = "server-invalid"
	secretMissing  reason = "secret-missing"
	volumeMismatch reason = "volume-mismatch"
	prepareFailed  reason = "prepare-failed"
)

// failure is an error with its own reason.
type failure struct {
	reason reason
	error
}

func fail(reason reason, format string, args ...any) error {
	return failure{reason, fmt.Errorf(format, args...)}
}

// reasonFor returns a failure's reason. Any other error is prepare-failed, so that a problem on
// our side never blames the stored settings.
func reasonFor(err error) reason {
	if failure, ok := errors.AsType[failure](err); ok {
		return failure.reason
	}
	return prepareFailed
}

var serverID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// patchEntry is one managed key that write-file sets.
type patchEntry struct {
	Key     string           `json:"key"`
	Pointer jsontext.Pointer `json:"pointer"`
	Value   jsontext.Value   `json:"value"`
}

// prepare turns a server's stored settings into game.env and managed files, before each start.
func prepare(host Host, logger *log.Logger, id string) error {
	if !serverID.MatchString(id) {
		return fail(serverInvalid, "%q is not a server id", id)
	}
	ctx := context.Background() // The launcher limits the whole command to 120 s.
	client, err := newParameterClient(ctx)
	if err != nil {
		return err
	}
	pkg, record, err := readServer(ctx, client, id)
	if err != nil {
		return err
	}
	secrets, err := readSecrets(ctx, client, id, pkg)
	if err != nil {
		return err
	}
	if err := checkVolume(host, logger); err != nil {
		return err
	}
	if err := ensureWorldDir(host, id, pkg.Runtime.DataOwner); err != nil {
		return err
	}
	envFile, err := renderEnvFile(pkg, record, secrets)
	if err != nil {
		return err
	}
	if err := writeEnvFile(host.path(envFilePath), envFile); err != nil {
		return err
	}
	return writeManagedFiles(host, logger, id, pkg, record)
}

func readServer(ctx context.Context, client parameterClient, id string) (*catalog.Package, *catalog.Record, error) {
	packageName, recordName := parameterPrefix+"packages/"+id, parameterPrefix+"servers/"+id
	parameters, err := client.get(ctx, packageName, recordName)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range []string{packageName, recordName} {
		if _, ok := parameters[name]; !ok {
			return nil, nil, fail(serverInvalid, "%s doesn't exist", name)
		}
	}
	pkg, err := catalog.ParsePackage([]byte(parameters[packageName]))
	if err != nil {
		return nil, nil, err
	}
	if err := checkPackage(pkg); err != nil {
		return nil, nil, err
	}
	record, err := pkg.ParseRecord([]byte(parameters[recordName]))
	if err != nil {
		return nil, nil, fail(serverInvalid, "%w", err)
	}
	return pkg, record, nil
}

// checkPackage checks the fields that ParsePackage leaves alone. Synth checks them first, but a
// projection without a dataOwner would run write-file as root.
func checkPackage(pkg *catalog.Package) error {
	if owner := pkg.Runtime.DataOwner; owner.UID < 1 || owner.GID < 1 {
		return errors.New("the projection's dataOwner is missing or root")
	}
	for _, setting := range pkg.Settings {
		target := setting.Target
		isFile := slices.ContainsFunc(pkg.Files, func(file catalog.File) bool { return file.ID == target.File })
		if (target.Env != "") == isFile || (setting.Secret && isFile) {
			return fmt.Errorf("the projection's setting %s has no usable target", setting.Key)
		}
	}
	return nil
}

// readSecrets returns the package's stored secrets by setting key. They all passed their schema.
func readSecrets(ctx context.Context, client parameterClient, id string, pkg *catalog.Package) (map[string]string, error) {
	prefix := parameterPrefix + "secrets/" + id + "/"
	var names []string
	for _, setting := range pkg.Settings {
		if setting.Secret {
			names = append(names, prefix+setting.Key)
		}
	}
	parameters, err := client.get(ctx, names...)
	if err != nil {
		return nil, err
	}
	secrets := map[string]string{}
	for _, setting := range pkg.Settings {
		if !setting.Secret {
			continue
		}
		value, ok := parameters[prefix+setting.Key]
		if !ok {
			if setting.Required {
				return nil, fail(secretMissing, "the required secret %s isn't set", setting.Key)
			}
			continue
		}
		if err := pkg.CheckSecret(setting.Key, value); err != nil {
			return nil, fail(secretMissing, "a stored secret must be entered again: %w", err)
		}
		secrets[setting.Key] = value
	}
	return secrets, nil
}

// renderEnvFile lists runtime.env sorted by name, then the env settings in the package's order.
// docker run takes each value as it is, up to the end of the line.
func renderEnvFile(pkg *catalog.Package, record *catalog.Record, secrets map[string]string) ([]byte, error) {
	var file bytes.Buffer
	add := func(name, value string) error {
		if strings.ContainsAny(value, "\r\n\x00") {
			return fmt.Errorf("the value of %s has a line break or NUL, which could add another variable", name)
		}
		_, err := fmt.Fprintf(&file, "%s=%s\n", name, value)
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(pkg.Runtime.Env)) {
		if err := add(name, pkg.Runtime.Env[name]); err != nil {
			return nil, err
		}
	}
	for _, setting := range pkg.Settings {
		if setting.Target.Env == "" {
			continue
		}
		var value string
		if setting.Secret {
			secret, ok := secrets[setting.Key]
			if !ok {
				continue
			}
			value = secret
		} else {
			value = envValue(record.Values[setting.Key], setting.Target)
		}
		if err := add(setting.Target.Env, value); err != nil {
			return nil, err
		}
	}
	return file.Bytes(), nil
}

func envValue(value any, target catalog.Target) string {
	switch value := value.(type) {
	case bool:
		text := target.False
		if value {
			text = target.True
		}
		if text != nil {
			return *text
		}
		return strconv.FormatBool(value)
	case json.Number:
		return value.String()
	default:
		return value.(string) // A setting is a boolean, a number or a string.
	}
}

// writeEnvFile replaces the env-file in one step, so a crash can't leave half of it.
func writeEnvFile(path string, content []byte) error {
	temp := path + ".tmp"
	defer os.Remove(temp) // Fails after the rename, when there is nothing to remove.
	if err := os.WriteFile(temp, content, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// writeManagedFiles runs write-file for each file with managed keys. It runs as the game's own
// user in a sandbox, because the game's container can plant anything in the world directory.
func writeManagedFiles(host Host, logger *log.Logger, id string, pkg *catalog.Package, record *catalog.Record) error {
	worldDir := worldsDir + "/" + id
	for _, file := range pkg.Files {
		var patch []patchEntry
		for _, setting := range pkg.Settings {
			if setting.Target.File != file.ID {
				continue
			}
			value, err := jsonv2.Marshal(record.Values[setting.Key])
			if err != nil {
				return fmt.Errorf("setting %s has no JSON form", setting.Key)
			}
			patch = append(patch, patchEntry{setting.Key, setting.Target.Pointer, value})
		}
		if patch == nil {
			continue
		}
		stdin, err := jsonv2.Marshal(patch)
		if err != nil {
			return fmt.Errorf("the patch for %s has no JSON form", file.Path)
		}
		owner := pkg.Runtime.DataOwner
		if err := host.Exec(bytes.NewReader(stdin), logger.Writer(), logger.Writer(), "systemd-run",
			"--pipe", "--wait", "--collect", "--uid="+strconv.Itoa(owner.UID), "--gid="+strconv.Itoa(owner.GID),
			"-p", "NoNewPrivileges=yes", "-p", "PrivateNetwork=yes", "-p", "ProtectSystem=strict",
			"-p", "ReadWritePaths="+worldDir, "-p", "MemoryMax=256M", "-p", "RuntimeMaxSec=30",
			binaryPath, "write-file", worldDir, file.Path,
		); err != nil {
			return fmt.Errorf("write-file for %s failed: %s", file.Path, execProblem(err))
		}
	}
	return nil
}

// execProblem describes an error of Host.Exec without quoting it.
func execProblem(err error) string {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ProcessState.String()
	}
	return "the program did not run"
}
