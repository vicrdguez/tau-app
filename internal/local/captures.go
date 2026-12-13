package local

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Capture documents belong to one paired server. Their hashed keys have no
// path segments. The client owns their encoding and the draft-to-key mapping.
func (s Server) ReadCapture(key [32]byte) ([]byte, error) {
	return s.profile.store.read(slug(s.url), captureName(key))
}

// WriteCapture atomically replaces a capture document. Nil discards it.
func (s Server) WriteCapture(key [32]byte, data []byte) error {
	dir, name := slug(s.url), captureName(key)
	if data == nil {
		return s.profile.store.removeFile(dir, name)
	}
	return s.profile.store.write(dir, name, data)
}

func captureName(key [32]byte) string { return fmt.Sprintf("capture-%x", key) }

func (d disk) removeFile(slug, name string) error {
	dir, err := d.directory(slug, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncDir(dir)
}

func (m *memory) removeFile(dir, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.docs, [2]string{dir, name})
	return nil
}
