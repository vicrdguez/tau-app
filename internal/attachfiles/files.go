// Package attachfiles lists and captures local files without exposing their
// source paths to the consumer of the listing or captured batch.
package attachfiles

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

	"tau/internal/content"
)

// MaxFiles and MaxBytes bound the batch and let callers preview the limits.
const (
	MaxFiles = 128
	MaxBytes = 16 << 20
)

const (
	maxEntries = 4096
	maxDepth   = 32

	dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
)

// Kind identifies what the picker asked the user to select.
type Kind uint8

const (
	File Kind = iota
	Folder
)

// Candidate holds review metadata and a private source path from Scan.
type Candidate struct {
	path string
	name string
	size int64
}

// Name returns the original relative name, not an escaped display label.
func (c Candidate) Name() string { return c.name }

// Size is a review hint, not a read limit or a promise that the file is unchanged.
func (c Candidate) Size() int64 { return c.size }

// Snapshot carries only a relative name and captured bytes. Bytes is an
// immutable binary string, not necessarily UTF-8.
type Snapshot struct {
	Name  string
	Bytes string
}

// Scan lists metadata for a picked file or folder without reading file contents.
func Scan(path string, kind Kind) ([]Candidate, error) {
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
	case File:
		dir, name, err := openParent(path)
		if err != nil {
			return nil, err
		}
		defer unix.Close(dir)
		stat, err := statEntry(dir, name)
		if err != nil {
			return nil, err
		}
		if stat.Mode&unix.S_IFMT != unix.S_IFREG {
			return nil, errors.New("choose a regular file, not a link or special file")
		}
		row, err := newCandidate(path, name, stat.Size)
		if err != nil {
			return nil, err
		}
		return []Candidate{row}, nil
	case Folder:
		fd, err := openDir(path)
		if err != nil {
			return nil, err
		}
		budget := maxEntries
		var rows []Candidate
		if err := walkDir(fd, path, "", 0, &budget, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, errors.New("no visible regular files in this folder")
		}
		slices.SortFunc(rows, func(a, b Candidate) int { return strings.Compare(a.name, b.name) })
		return rows, nil
	default:
		return nil, errors.New("unknown attachment picker kind")
	}
}

func newCandidate(path, name string, size int64) (Candidate, error) {
	if !utf8.ValidString(name) {
		return Candidate{}, errors.New("a filename is not valid UTF-8; choose individual files instead")
	}
	return Candidate{path: path, name: name, size: size}, nil
}

// openDir walks from / by descriptor so O_NOFOLLOW applies to every
// component, including hidden ancestors of an explicit pick.
func openDir(path string) (int, error) {
	fd, err := unix.Open("/", dirFlags, 0)
	if err != nil || path == "/" {
		return fd, err
	}
	for name := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
		next, err := unix.Openat(fd, name, dirFlags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, fmt.Errorf("%q: %w", content.Escape(name), err)
		}
		fd = next
	}
	return fd, nil
}

func openParent(path string) (dir int, name string, err error) {
	if path == "/" {
		return -1, "", errors.New("choose a regular file")
	}
	dir, err = openDir(filepath.Dir(path))
	return dir, filepath.Base(path), err
}

func statEntry(dir int, name string) (unix.Stat_t, error) {
	var stat unix.Stat_t
	err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	return stat, err
}

// walkDir takes ownership of fd. It charges every entry against one
// budget but never stats a hidden descendant or walks into it.
func walkDir(fd int, root, relative string, depth int, budget *int, rows *[]Candidate) error {
	dir := os.NewFile(uintptr(fd), "attachment directory")
	defer dir.Close()
	if depth > maxDepth {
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
			stat, err := statEntry(fd, name)
			if err != nil {
				return fmt.Errorf("%q: %w", content.Escape(child), err)
			}
			switch stat.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				next, err := unix.Openat(fd, name, dirFlags, 0)
				if err != nil {
					return fmt.Errorf("%q: %w", content.Escape(child), err)
				}
				if err := walkDir(next, root, child, depth+1, budget, rows); err != nil {
					return err
				}
			case unix.S_IFREG:
				row, err := newCandidate(filepath.Join(root, child), child, stat.Size)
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

// Capture reopens only the selected regular files, checks fresh sizes, and
// returns the whole batch in the supplied order or none.
func Capture(rows []Candidate) ([]Snapshot, error) {
	if len(rows) == 0 || len(rows) > MaxFiles {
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

	var remaining int64 = MaxBytes
	for _, row := range rows {
		if !validName(row.name) {
			return nil, fmt.Errorf("%q: use a relative attachment name without control characters or backslashes", content.Escape(row.name))
		}
		file, stat, err := openFile(row.path)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", content.Escape(row.name), err)
		}
		files = append(files, opened{file, stat})
		if stat.Size < 0 || stat.Size > remaining {
			return nil, errors.New("selected files exceed 16 MiB")
		}
		remaining -= stat.Size
	}

	snapshots := make([]Snapshot, 0, len(rows))
	for i, f := range files {
		name := rows[i].name
		data, err := readFile(f.file, f.stat)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", content.Escape(name), err)
		}
		snapshots = append(snapshots, Snapshot{Name: name, Bytes: data})
	}
	return snapshots, nil
}

func validName(name string) bool {
	if !fs.ValidPath(name) || name == "." || strings.ContainsRune(name, '\\') || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		c := name[0] | 0x20 // ASCII case fold
		return c < 'a' || c > 'z'
	}
	return true
}

var errChanged = errors.New("file changed while being captured; choose it again")

func openFile(path string) (*os.File, unix.Stat_t, error) {
	dir, name, err := openParent(path)
	if err != nil {
		return nil, unix.Stat_t{}, err
	}
	defer unix.Close(dir)
	before, err := statEntry(dir, name)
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
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || !sameFile(before, stat) {
		unix.Close(fd)
		return nil, unix.Stat_t{}, errChanged
	}
	return os.NewFile(uintptr(fd), "attachment file"), stat, nil
}

func sameFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// readFile is given the descriptor and size accepted by preflight. Read
// only that many bytes, and reject both short reads and metadata changes.
func readFile(file *os.File, before unix.Stat_t) (string, error) {
	data := make([]byte, before.Size)
	if _, err := io.ReadFull(file, data); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return "", errChanged
		}
		return "", err
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &after); err != nil {
		return "", err
	}
	if !sameFile(before, after) {
		return "", errChanged
	}
	return string(data), nil
}
