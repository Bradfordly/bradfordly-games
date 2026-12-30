package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// tempName is the temp file's fixed name. Each write removes what an earlier one left there.
const tempName = ".game-agent.tmp"

// replaceFile replaces the file at name, relative to dir, with what edit makes of its content. An
// absent file counts as {}. The game's container can write in dir, so replaceFile never follows a
// symlink or leaves dir, and it refuses anything but a regular file with one link. If it fails, the
// file is unchanged.
func replaceFile(dir, name string, edit func([]byte) ([]byte, error)) error {
	parts := strings.Split(name, "/")
	if slices.ContainsFunc(parts, func(part string) bool { return part == "" || part == "." || part == ".." }) {
		return errors.New("the path is not a plain relative path")
	}
	parents, base := parts[:len(parts)-1], parts[len(parts)-1]

	// Only root can write above dir.
	above, err := os.Open(filepath.Dir(dir))
	if err != nil {
		return err
	}
	defer above.Close()
	root, err := openBeneath(above, filepath.Base(dir), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer root.Close()

	existing, err := readBeneath(root, name)
	if errors.Is(err, unix.ENOENT) {
		existing = []byte("{}")
	} else if err != nil {
		return err
	}
	content, err := edit(existing)
	if err != nil {
		return err
	}

	parent := root
	for _, part := range parents {
		if err := unix.Mkdirat(int(parent.Fd()), part, 0o750); err != nil && err != unix.EEXIST {
			return fmt.Errorf("creating %s: %w", part, err)
		}
		child, err := openBeneath(parent, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		defer child.Close()
		parent = child
	}
	return replaceIn(parent, base, content)
}

// openBeneath opens name below dir without following any symlink.
func openBeneath(dir *os.File, name string, flags, mode uint64) (*os.File, error) {
	fd, err := unix.Openat2(int(dir.Fd()), name, &unix.OpenHow{
		Flags:   flags | unix.O_CLOEXEC,
		Mode:    mode,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", name, err)
	}
	return os.NewFile(uintptr(fd), name), nil
}

func readBeneath(dir *os.File, name string) ([]byte, error) {
	// O_NONBLOCK keeps a FIFO from blocking the open.
	file, err := openBeneath(dir, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return nil, err
	}
	switch {
	case stat.Mode&unix.S_IFMT != unix.S_IFREG:
		return nil, errors.New("it is not a regular file")
	case stat.Nlink != 1:
		return nil, errors.New("it has more than one hard link")
	case stat.Size > maxFileBytes:
		return nil, fmt.Errorf("it is over %d bytes", maxFileBytes)
	}
	// The limit holds even if the file grows. The extra byte makes edit refuse such a file.
	return io.ReadAll(io.LimitReader(file, maxFileBytes+1))
}

// replaceIn writes content to a temp file in dir and renames it over name.
func replaceIn(dir *os.File, name string, content []byte) (err error) {
	dirFD := int(dir.Fd())
	if err := unix.Unlinkat(dirFD, tempName, 0); err != nil && err != unix.ENOENT {
		return fmt.Errorf("removing an old temp file: %w", err)
	}
	temp, err := openBeneath(dir, tempName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			unix.Unlinkat(dirFD, tempName, 0)
		}
	}()
	_, err = temp.Write(content)
	if err == nil {
		err = temp.Sync()
	}
	if err := errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return unix.Renameat(dirFD, tempName, dirFD, name)
}
