package local_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"tau/go/internal/local"
)

func tokenDirs(t *testing.T) (profileDir, tokenDir string) {
	t.Helper()
	home := t.TempDir()
	profileDir, tokenDir = filepath.Join(home, "profile"), filepath.Join(home, "tokens")
	t.Setenv("HOME", home)
	t.Setenv("TAU_CLIENT_DIR", profileDir)
	t.Setenv("TAU_TOKEN_DIR", tokenDir)
	return profileDir, tokenDir
}

func openTokenOverride(t *testing.T, a local.Tokens) local.Profile {
	t.Helper()
	p, err := local.Open("", a)
	return must(t, p, err)
}

func TestTokenDirRoundTrip(t *testing.T) {
	profileDir, _ := tokenDirs(t)
	s := remember(t, openTokenOverride(t, nil), " HTTPS://EXAMPLE.test:443/ ")
	if s.URL() != first {
		t.Fatalf("server URL: %q", s.URL())
	}
	s = current(t, openTokenOverride(t, nil))
	got, err := s.Token()
	if must(t, got, err) != secret {
		t.Fatal("file token not restored")
	}
	if bytes.Contains(file(t, filepath.Join(profileDir, "client.toml")), []byte(secret)) {
		t.Fatal("client config contains the file token")
	}
}

func TestTokenDirPermissions(t *testing.T) {
	_, tokenDir := tokenDirs(t)
	remember(t, openTokenOverride(t, &tokens{}), first)
	files := 0
	check(t, filepath.WalkDir(tokenDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		want := fs.FileMode(0700)
		if !d.IsDir() {
			files++
			want = 0600
		}
		if mode := info.Mode(); mode != want && mode != want|fs.ModeDir {
			t.Errorf("%s: mode %v; want %04o", path, mode, want)
		}
		return nil
	}))
	if files != 1 {
		t.Errorf("token directory has %d files; want one", files)
	}
}

func TestTokenDirServerIsolationAndForget(t *testing.T) {
	_, tokenDir := tokenDirs(t)
	p := openTokenOverride(t, nil)
	a := remember(t, p, first+"/Api")
	const otherToken = "tau.laptop.OTHER-SYNTHETIC"
	b, err := p.Remember(first+"/api", "laptop", otherToken)
	b = must(t, b, err)
	got, err := a.Token()
	if must(t, got, err) != secret {
		t.Fatal("other server overwrote the first token")
	}
	check(t, a.Forget())
	check(t, a.Forget())
	if _, err := a.Token(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("forgotten token: %v", err)
	}
	reopened := current(t, openTokenOverride(t, nil))
	got, err = reopened.Token()
	if reopened.URL() != b.URL() || must(t, got, err) != otherToken {
		t.Fatal("forget changed the other server or its token")
	}
	check(t, reopened.Forget())
	check(t, filepath.WalkDir(tokenDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			t.Errorf("forgotten token file remains: %s", path)
		}
		return err
	}))
}

func TestTokenDirNeverCallsOSAdapter(t *testing.T) {
	tokenDirs(t)
	a := &tokens{}
	s := remember(t, openTokenOverride(t, a), first)
	_, err := s.Token()
	check(t, err)
	check(t, s.Forget())
	if _, err := s.Token(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("forgotten token: %v", err)
	}
	if a.calls != 0 {
		t.Errorf("token override made %d OS adapter calls", a.calls)
	}
}

func TestTokenDirRejectsPublicDirectoryWithoutFallback(t *testing.T) {
	_, tokenDir := tokenDirs(t)
	check(t, os.Mkdir(tokenDir, 0700))
	check(t, os.Chmod(tokenDir, 0755))
	a := &tokens{}
	p := openTokenOverride(t, a)
	if _, err := p.Remember(first, "laptop", secret); err == nil {
		t.Error("paired with a public token directory")
	}
	if a.calls != 0 {
		t.Error("used the OS adapter after a file store failure")
	}
	if _, ok, err := p.Current(); ok || err != nil {
		t.Fatalf("published a pairing without saving its token: ok=%v err=%v", ok, err)
	}
}

func TestMemoryIgnoresDiskOverrides(t *testing.T) {
	profileDir, tokenDir := tokenDirs(t)
	p := local.Memory()
	s := remember(t, p, first)
	got, err := current(t, p).Token()
	if must(t, got, err) != secret {
		t.Fatal("memory token not restored")
	}
	check(t, s.Forget())
	for _, dir := range []string{profileDir, tokenDir} {
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("memory touched %s: %v", dir, err)
		}
	}
}
