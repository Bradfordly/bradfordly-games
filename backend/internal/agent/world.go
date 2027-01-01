package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"

	"github.com/Bradfordly/bradfordly-games/backend/internal/catalog"
)

const (
	volumePinPath = "/etc/bradfordly-games/data-volume-id"
	dataMount     = "/srv"
	worldsDir     = dataMount + "/games"
)

var (
	volumeID   = regexp.MustCompile(`^vol-[0-9a-f]+$`)
	diskDevice = regexp.MustCompile(`^/dev/([a-z0-9]+)$`)
)

// checkVolume checks that the pinned data volume is the one mounted at /srv. Without this, a new
// and empty volume would look like a server that never ran.
func checkVolume(host Host, logger *log.Logger) error {
	pin, err := os.ReadFile(host.path(volumePinPath))
	if err != nil {
		return err
	}
	pinned := strings.TrimSpace(string(pin))
	if !volumeID.MatchString(pinned) {
		return fmt.Errorf("%s doesn't hold a volume id", volumePinPath)
	}

	var source bytes.Buffer
	if err := host.Exec(nil, &source, logger.Writer(), "findmnt", "-no", "SOURCE", dataMount); err != nil {
		return fmt.Errorf("findmnt found no mount at %s: %s", dataMount, execProblem(err))
	}
	disk := diskDevice.FindStringSubmatch(strings.TrimSpace(source.String()))
	if disk == nil {
		return fmt.Errorf("the source of %s is not one whole disk: %q", dataMount, source.String())
	}
	serial, err := os.ReadFile(host.path("/sys/block/" + disk[1] + "/device/serial"))
	if err != nil {
		return err
	}
	// An EBS disk's serial is its volume id without the hyphen.
	if mounted := strings.TrimSpace(string(serial)); mounted != strings.Replace(pinned, "-", "", 1) {
		return fail(volumeMismatch, "%s is on %q, but the pinned volume is %s", dataMount, mounted, pinned)
	}
	return nil
}

// ensureWorldDir creates a server's world directory, or checks the one that exists.
func ensureWorldDir(host Host, id string, owner catalog.Owner) error {
	// The sandbox user must be able to reach its own directory below this one.
	if err := createDir(host.path(worldsDir), 0o755, nil); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	worldDir := path.Join(worldsDir, id)
	err := createDir(host.path(worldDir), 0o750, &owner)
	if !errors.Is(err, fs.ErrExist) {
		return err
	}

	info, err := os.Lstat(host.path(worldDir))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", worldDir)
	}
	stat := info.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != owner.UID || int(stat.Gid) != owner.GID {
		return fmt.Errorf("owner-mismatch: %s is owned by %d:%d, but the package's dataOwner is %d:%d",
			worldDir, stat.Uid, stat.Gid, owner.UID, owner.GID)
	}
	return nil
}

// createDir creates a directory with exactly this mode, whatever the umask is. If it can't finish,
// it removes the directory, because one with the wrong owner would stop every later start.
func createDir(name string, mode os.FileMode, owner *catalog.Owner) (err error) {
	if err := os.Mkdir(name, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(name)
		}
	}()
	if owner != nil {
		if err := os.Chown(name, owner.UID, owner.GID); err != nil {
			return err
		}
	}
	return os.Chmod(name, mode)
}
