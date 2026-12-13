package app

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	attachMaxFiles   = 128
	attachMaxBytes   = 16 << 20
	attachMaxEntries = 4096
	attachMaxDepth   = 32

	attachDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
)

type attachFileKind uint8

const (
	attachFile attachFileKind = iota
	attachFolder
)

// attachCandidate is device-only. Size is a hint for review, not a read limit
// or a promise that the source is still unchanged.
type attachCandidate struct {
	path string
	name string
	size int64
}

// attachSnapshot is safe to pass on to the composer. Bytes is an immutable
// binary string, not necessarily UTF-8. Neither field contains a device path.
type attachSnapshot struct {
	Name  string
	Bytes string
}

// scanAttachFiles runs off the UI thread. It lists metadata only.
func scanAttachFiles(path string, kind attachFileKind) ([]attachCandidate, error) {
	if !filepath.IsAbs(path) || slices.Contains(strings.Split(path, "/"), "..") {
		return nil, errors.New("choose an absolute device path without '..'")
	}
	path = filepath.Clean(path)
	// macOS native dialogs can return either spelling of these system paths.
	// Translate only these fixed aliases, never resolve a user symlink.
	if runtime.GOOS == "darwin" {
		top, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		if top == "tmp" || top == "var" {
			path = "/private" + path
		}
	}

	switch kind {
	case attachFile:
		dir, name, err := attachParent(path)
		if err != nil {
			return nil, err
		}
		defer unix.Close(dir)
		stat, err := statAttachEntry(dir, name)
		if err != nil {
			return nil, err
		}
		if stat.Mode&unix.S_IFMT != unix.S_IFREG {
			return nil, errors.New("choose a regular file, not a link or special file")
		}
		row, err := newAttachCandidate(path, name, stat.Size)
		if err != nil {
			return nil, err
		}
		return []attachCandidate{row}, nil
	case attachFolder:
		fd, err := openAttachDir(path)
		if err != nil {
			return nil, err
		}
		budget := attachMaxEntries
		var rows []attachCandidate
		if err := walkAttachDir(fd, path, "", 0, &budget, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, errors.New("no visible regular files in this folder")
		}
		slices.SortFunc(rows, func(a, b attachCandidate) int { return strings.Compare(a.name, b.name) })
		return rows, nil
	default:
		return nil, errors.New("unknown attachment picker kind")
	}
}

func newAttachCandidate(path, name string, size int64) (attachCandidate, error) {
	if !utf8.ValidString(name) {
		return attachCandidate{}, errors.New("a filename is not valid UTF-8; choose individual files instead")
	}
	return attachCandidate{path: path, name: name, size: size}, nil
}

// openAttachDir walks from / by descriptor so O_NOFOLLOW applies to every
// component, including hidden ancestors of an explicit pick.
func openAttachDir(path string) (int, error) {
	fd, err := unix.Open("/", attachDirFlags, 0)
	if err != nil || path == "/" {
		return fd, err
	}
	for name := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
		next, err := unix.Openat(fd, name, attachDirFlags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, fmt.Errorf("%q: %w", attachDisplayName(name), err)
		}
		fd = next
	}
	return fd, nil
}

func attachParent(path string) (dir int, name string, err error) {
	if path == "/" {
		return -1, "", errors.New("choose a regular file")
	}
	dir, err = openAttachDir(filepath.Dir(path))
	return dir, filepath.Base(path), err
}

func statAttachEntry(dir int, name string) (unix.Stat_t, error) {
	var stat unix.Stat_t
	err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	return stat, err
}

// walkAttachDir takes ownership of fd. It charges every entry against one
// budget but never stats a hidden descendant or walks into it.
func walkAttachDir(fd int, root, relative string, depth int, budget *int, rows *[]attachCandidate) error {
	dir := os.NewFile(uintptr(fd), "attachment directory")
	defer dir.Close()
	if depth > attachMaxDepth {
		return errors.New("folder is too deep; choose a subfolder")
	}
	for {
		names, err := dir.Readdirnames(min(128, *budget+1))
		for _, name := range names {
			if *budget == 0 {
				return errors.New("folder has too many entries; choose a subfolder")
			}
			*budget--
			if strings.HasPrefix(name, ".") {
				continue
			}
			child := filepath.Join(relative, name)
			stat, err := statAttachEntry(fd, name)
			if err != nil {
				return fmt.Errorf("%q: %w", attachDisplayName(child), err)
			}
			switch stat.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				next, err := unix.Openat(fd, name, attachDirFlags, 0)
				if err != nil {
					return fmt.Errorf("%q: %w", attachDisplayName(child), err)
				}
				if err := walkAttachDir(next, root, child, depth+1, budget, rows); err != nil {
					return err
				}
			case unix.S_IFREG:
				row, err := newAttachCandidate(filepath.Join(root, child), child, stat.Size)
				if err != nil {
					return err
				}
				*rows = append(*rows, row)
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// captureAttachFiles runs off the UI thread after review. It reopens only the
// selected regular files, checks fresh sizes, and returns the whole batch or none.
func captureAttachFiles(rows []attachCandidate) ([]attachSnapshot, error) {
	if len(rows) == 0 || len(rows) > attachMaxFiles {
		return nil, errors.New("choose between 1 and 128 files")
	}
	type opened struct {
		file *os.File
		stat unix.Stat_t
	}
	files := make([]opened, 0, len(rows))
	defer func() {
		for _, f := range files {
			f.file.Close()
		}
	}()

	var remaining int64 = attachMaxBytes
	for _, row := range rows {
		if !validAttachName(row.name) {
			return nil, fmt.Errorf("%q: use a relative attachment name without control characters or backslashes", attachDisplayName(row.name))
		}
		file, stat, err := openAttachFile(row.path)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", attachDisplayName(row.name), err)
		}
		files = append(files, opened{file, stat})
		if stat.Size < 0 || stat.Size > remaining {
			return nil, errors.New("selected files exceed 16 MiB")
		}
		remaining -= stat.Size
	}

	snapshots := make([]attachSnapshot, 0, len(rows))
	for i, f := range files {
		name := rows[i].name
		data, err := readAttachFile(f.file, f.stat)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", attachDisplayName(name), err)
		}
		snapshots = append(snapshots, attachSnapshot{Name: name, Bytes: data})
	}
	return snapshots, nil
}

func validAttachName(name string) bool {
	if !fs.ValidPath(name) || name == "." || strings.ContainsRune(name, '\\') || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		c := name[0] | 0x20 // ASCII case fold
		return c < 'a' || c > 'z'
	}
	return true
}

var errAttachChanged = errors.New("file changed while being captured; choose it again")

func openAttachFile(path string) (*os.File, unix.Stat_t, error) {
	dir, name, err := attachParent(path)
	if err != nil {
		return nil, unix.Stat_t{}, err
	}
	defer unix.Close(dir)
	before, err := statAttachEntry(dir, name)
	if err != nil {
		return nil, unix.Stat_t{}, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, unix.Stat_t{}, errors.New("not a regular file")
	}
	// If a FIFO is swapped in after stat, open must not block. Check the
	// opened descriptor before reading anything, not the path again.
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, unix.Stat_t{}, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		unix.Close(fd)
		return nil, unix.Stat_t{}, err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || !sameAttachFile(before, stat) {
		unix.Close(fd)
		return nil, unix.Stat_t{}, errAttachChanged
	}
	return os.NewFile(uintptr(fd), "attachment file"), stat, nil
}

func sameAttachFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// readAttachFile is given the descriptor and size accepted by preflight. Read
// only that many bytes, and reject both short reads and metadata changes.
func readAttachFile(file *os.File, before unix.Stat_t) (string, error) {
	data := make([]byte, before.Size)
	if _, err := io.ReadFull(file, data); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return "", errAttachChanged
		}
		return "", err
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &after); err != nil {
		return "", err
	}
	if !sameAttachFile(before, after) {
		return "", errAttachChanged
	}
	return string(data), nil
}
