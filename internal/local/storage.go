package local

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// A blank directory selects the profile root. Otherwise dir is a server slug.
// Callers choose the document and validate its contents; backends own I/O.
type snapshots interface {
	read(dir, file string) ([]byte, error)
	write(dir, file string, data []byte) error
	remove(dir string) error
	removeFile(dir, file string) error
}

type disk string

func (d disk) directory(slug string, create bool) (string, error) {
	root := string(d)
	if err := ensureDir(root, true, create); err != nil {
		return "", err
	}
	if slug == "" {
		return root, nil
	}
	servers := filepath.Join(root, "servers")
	if err := ensureDir(servers, true, create); err != nil {
		return "", err
	}
	dir := filepath.Join(servers, slug)
	return dir, ensureDir(dir, true, create)
}

// Existing ancestors outside the profile are caller-selected (including the
// usual symlinked home paths). Managed directories themselves must be private
// and not symlinks. The private profile assumes one writer, not a shared FS.
func ensureDir(path string, private, create bool) error {
	stat := os.Lstat
	if !private {
		stat = os.Stat
	}
	info, err := stat(path)
	if errors.Is(err, fs.ErrNotExist) && create {
		parent := filepath.Dir(path)
		if err := ensureDir(parent, false, true); err != nil {
			return err
		}
		if err := os.Mkdir(path, 0700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return ensureDir(path, private, false)
			}
			return err
		}
		return syncDir(parent)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || private && info.Mode().Perm()&0077 != 0 {
		return &fs.PathError{Op: "open private directory", Path: path, Err: fs.ErrPermission}
	}
	return nil
}

func (d disk) read(slug, name string) ([]byte, error) {
	dir, err := d.directory(slug, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, &fs.PathError{Op: "read regular file", Path: path, Err: fs.ErrInvalid}
	}
	return os.ReadFile(path)
}

func (d disk) write(slug, name string, data []byte) error {
	dir, err := d.directory(slug, true)
	if err != nil {
		return err
	}
	return atomicWrite(dir, name, data)
}

func atomicWrite(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (d disk) remove(slug string) error {
	dir, err := d.directory(slug, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dir))
}

// Memory creates a fresh process-local profile for demo. Seed the selected
// server and its fixture.local snapshots through Remember and Server.Write.
func Memory() Profile {
	m := &memory{docs: make(map[[2]string][]byte), tokens: make(map[[2]string]string)}
	return Profile{store: m, tokens: m}
}

type memory struct {
	mu     sync.Mutex
	docs   map[[2]string][]byte
	tokens map[[2]string]string
}

func (m *memory) read(dir, file string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return bytes.Clone(m.docs[[2]string{dir, file}]), nil
}

func (m *memory) write(dir, file string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs[[2]string{dir, file}] = bytes.Clone(data)
	return nil
}

func (m *memory) remove(dir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.docs {
		if k[0] == dir {
			delete(m.docs, k)
		}
	}
	return nil
}

func (m *memory) Load(service, account string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	token, ok := m.tokens[[2]string{service, account}]
	if !ok {
		return "", fs.ErrNotExist
	}
	return token, nil
}

func (m *memory) Save(service, account, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[[2]string{service, account}] = token
	return nil
}

func (m *memory) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tokens, [2]string{service, account})
	return nil
}
