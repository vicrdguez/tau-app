package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestAttachFilesFolderAndExplicitHiddenPaths(t *testing.T) {
	root := attachTestDir(t)
	folder := filepath.Join(root, ".ancestor", "folder")
	path := filepath.Join(folder, "sub", "keep.txt")
	attachTestWrite(t, path, "original\x00\xff")
	attachTestWrite(t, filepath.Join(folder, "skip.txt"), "skip")
	dotFile := filepath.Join(folder, ".dot")
	attachTestWrite(t, dotFile, "explicit")
	attachTestWrite(t, filepath.Join(folder, ".git", "config"), "private")
	attachTestSymlink(t, folder, filepath.Join(folder, "loop"))
	attachTestSymlink(t, path, filepath.Join(folder, "alias"))
	attachTestFIFO(t, filepath.Join(folder, "pipe"))

	rows, err := scanAttachFiles(folder, attachFolder)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].name != "skip.txt" || rows[1].name != "sub/keep.txt" || rows[1].size != 10 {
		t.Fatalf("unexpected listing: %#v", rows)
	}
	if err := os.Remove(filepath.Join(folder, "skip.txt")); err != nil {
		t.Fatal(err)
	}
	if files, err := captureAttachFiles(rows); err == nil || len(files) != 0 {
		t.Fatalf("partial capture: %#v, %v", files, err)
	}
	files, err := captureAttachFiles(rows[1:])
	if err != nil {
		t.Fatal(err)
	}
	attachTestWrite(t, path, "edited")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	want := []attachSnapshot{{Name: "sub/keep.txt", Bytes: "original\x00\xff"}}
	if !slices.Equal(files, want) {
		t.Fatalf("got %#v, want %#v", files, want)
	}

	explicit, err := scanAttachFiles(dotFile, attachFile)
	if err != nil {
		t.Fatal(err)
	}
	got, err := captureAttachFiles(explicit)
	if !slices.Equal(got, []attachSnapshot{{Name: ".dot", Bytes: "explicit"}}) || err != nil {
		t.Fatalf("explicit file under hidden ancestor: %#v, %v", got, err)
	}
}

func TestAttachFilesMacDialogAlias(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS system alias")
	}
	root, err := os.MkdirTemp("/tmp", "attach-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	path := filepath.Join(root, "file")
	attachTestWrite(t, path, "data")
	rows, err := scanAttachFiles(path, attachFile)
	if err != nil {
		t.Fatal(err)
	}
	got, err := captureAttachFiles(rows)
	if err != nil || !slices.Equal(got, []attachSnapshot{{Name: "file", Bytes: "data"}}) {
		t.Fatalf("explicit /tmp path: %#v, %v", got, err)
	}
}

func TestAttachFilesRejectsWrongPaths(t *testing.T) {
	root := attachTestDir(t)
	path := filepath.Join(root, "file")
	attachTestWrite(t, path, "file")
	attachTestSymlink(t, path, filepath.Join(root, "file-link"))
	attachTestSymlink(t, root, filepath.Join(root, "dir-link"))
	attachTestFIFO(t, filepath.Join(root, "pipe"))
	for _, tc := range []struct {
		path string
		kind attachFileKind
	}{
		{"relative", attachFile},
		{root + "/../" + filepath.Base(root) + "/file", attachFile},
		{path, attachFolder},
		{root, attachFile},
		{filepath.Join(root, "missing"), attachFile},
		{filepath.Join(root, "file-link"), attachFile},
		{filepath.Join(root, "dir-link"), attachFolder},
		{filepath.Join(root, "dir-link", "file"), attachFile},
		{filepath.Join(root, "pipe"), attachFile},
	} {
		if rows, err := scanAttachFiles(tc.path, tc.kind); err == nil || len(rows) != 0 {
			t.Errorf("wrong path %q: %#v, %v", tc.path, rows, err)
		}
	}
	hiddenOnly := filepath.Join(root, "hidden-only")
	attachTestWrite(t, filepath.Join(hiddenOnly, ".file"), "hidden")
	if _, err := scanAttachFiles(hiddenOnly, attachFolder); err == nil {
		t.Fatal("a folder with no visible regular files was accepted")
	}
}

func TestAttachFilesRevalidatesAtCapture(t *testing.T) {
	for _, change := range []string{"ancestor link", "file link", "fifo", "removed"} {
		t.Run(change, func(t *testing.T) {
			root := attachTestDir(t)
			ancestor := filepath.Join(root, "visible")
			path := filepath.Join(ancestor, "data")
			attachTestWrite(t, path, "original")
			rows, err := scanAttachFiles(path, attachFile)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "ancestor link":
				moved := filepath.Join(root, ".moved")
				if err := os.Rename(ancestor, moved); err != nil {
					t.Fatal(err)
				}
				attachTestSymlink(t, moved, ancestor)
			default:
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if change == "file link" {
					target := filepath.Join(root, "replacement")
					attachTestWrite(t, target, "replacement")
					attachTestSymlink(t, target, path)
				}
				if change == "fifo" {
					attachTestFIFO(t, path)
				}
			}
			if files, err := captureAttachFiles(rows); err == nil || len(files) != 0 {
				t.Fatalf("captured after %s: %#v, %v", change, files, err)
			}
		})
	}
}

func TestAttachFilesChecksOpenedFileStability(t *testing.T) {
	// Mutate a real file between metadata validation and the bounded read;
	// a concurrent writer loop would only hit this window probabilistically.
	for _, contents := range []string{"edit", "longer", "x"} {
		t.Run(contents, func(t *testing.T) {
			path := filepath.Join(attachTestDir(t), "file")
			attachTestWrite(t, path, "orig")
			file, before, err := openAttachFile(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			attachTestWrite(t, path, contents)
			later := time.Unix(before.Mtim.Sec+60, 0)
			if err := os.Chtimes(path, later, later); err != nil {
				t.Fatal(err)
			}
			if _, err := readAttachFile(file, before); err == nil {
				t.Fatalf("captured %q with stale metadata", contents)
			}
		})
	}
}

func TestAttachFilesCaptureLimits(t *testing.T) {
	root := attachTestDir(t)
	for i := range 129 {
		attachTestWrite(t, filepath.Join(root, fmt.Sprintf("%03d", i)), "x")
	}
	rows, err := scanAttachFiles(root, attachFolder)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 129 {
		t.Fatalf("large folder was truncated: %d rows", len(rows))
	}
	for _, invalid := range [][]attachCandidate{nil, rows} {
		if files, err := captureAttachFiles(invalid); err == nil || len(files) != 0 {
			t.Fatalf("accepted %d files: %#v, %v", len(invalid), files, err)
		}
	}
	if files, err := captureAttachFiles(rows[:128]); err != nil || len(files) != 128 {
		t.Fatalf("128 files: got %d, %v", len(files), err)
	}

	// Review sizes are only hints. Bytes are measured again from opened files.
	attachTestSized(t, filepath.Join(root, "000"), 16<<20)
	if files, err := captureAttachFiles(rows[:1]); err != nil || len(files) != 1 || len(files[0].Bytes) != 16<<20 {
		t.Fatalf("exact byte limit: got %d snapshots, %v", len(files), err)
	}
	if files, err := captureAttachFiles(rows[:2]); err == nil || len(files) != 0 {
		t.Fatalf("accepted more than 16 MiB total: got %d snapshots, %v", len(files), err)
	}
}

func TestAttachFilesBoundsFolderTraversal(t *testing.T) {
	t.Run("depth", func(t *testing.T) {
		root := attachTestDir(t)
		dir := root
		for range 32 {
			dir = filepath.Join(dir, "d")
		}
		attachTestWrite(t, filepath.Join(dir, "file"), "x")
		if rows, err := scanAttachFiles(root, attachFolder); err != nil || len(rows) != 1 {
			t.Fatalf("32 directory levels: got %d rows, %v", len(rows), err)
		}
		if err := os.Mkdir(filepath.Join(dir, "too-deep"), 0700); err != nil {
			t.Fatal(err)
		}
		if rows, err := scanAttachFiles(root, attachFolder); err == nil || len(rows) != 0 {
			t.Fatalf("incomplete deep scan: got %d rows, %v", len(rows), err)
		}
	})
	t.Run("entries even if hidden", func(t *testing.T) {
		root := attachTestDir(t)
		attachTestWrite(t, filepath.Join(root, "visible", "file"), "x")
		for i := range 4094 { // The subfolder, its file, and these entries.
			attachTestWrite(t, filepath.Join(root, fmt.Sprintf(".hidden-%04d", i)), "")
		}
		if rows, err := scanAttachFiles(root, attachFolder); err != nil || len(rows) != 1 {
			t.Fatalf("4096 entries: got %d rows, %v", len(rows), err)
		}
		attachTestWrite(t, filepath.Join(root, ".one-more"), "")
		if rows, err := scanAttachFiles(root, attachFolder); err == nil || len(rows) != 0 {
			t.Fatalf("incomplete broad scan: got %d rows, %v", len(rows), err)
		}
	})
}

func TestAttachFilesUnsafeSnapshotNames(t *testing.T) {
	root := attachTestDir(t)
	for _, name := range []string{"C:drive.txt", "back\\slash.txt", "control\x1f.txt"} {
		path := filepath.Join(root, name)
		attachTestWrite(t, path, "data")
		rows, err := scanAttachFiles(path, attachFile)
		if err != nil {
			t.Fatal(err)
		}
		if files, err := captureAttachFiles(rows); err == nil || len(files) != 0 {
			t.Errorf("accepted %q: %#v, %v", name, files, err)
		}
	}
}

func TestAttachFilesFS4ErrorsEscapeNames(t *testing.T) {
	root := attachTestDir(t)
	dir := filepath.Join(root, "`dir`\u200b")
	path := filepath.Join(dir, "`file`\u202e")
	attachTestWrite(t, path, "data")
	rows, err := scanAttachFiles(path, attachFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	_, scanErr := scanAttachFiles(dir, attachFolder)
	_, captureErr := captureAttachFiles(rows)
	invalid := filepath.Join(root, "control\x1f.txt")
	attachTestWrite(t, invalid, "data")
	rejected, err := scanAttachFiles(invalid, attachFile)
	if err != nil {
		t.Fatal(err)
	}
	_, nameErr := captureAttachFiles(rejected)

	for _, tc := range []struct {
		stage, label string
		err          error
	}{
		{"scan", "`dir`U+200B", scanErr},
		{"capture", "`file`U+202E", captureErr},
		{"invalid name", "controlU+001F.txt", nameErr},
	} {
		if tc.err == nil || !strings.Contains(tc.err.Error(), tc.label) ||
			strings.ContainsAny(tc.err.Error(), "\u200b\u202e\x1f") {
			t.Errorf("%s: want a visible %q in the error, got %q", tc.stage, tc.label, tc.err)
		}
	}
}

func attachTestDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func attachTestWrite(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func attachTestSized(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func attachTestSymlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func attachTestFIFO(t *testing.T, path string) {
	t.Helper()
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(os.NewSyscallError("mkfifo", err))
	}
}
