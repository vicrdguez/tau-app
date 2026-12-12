package local_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tau/design"
	"tau/go/internal/local"
)

const (
	first  = "https://example.test"
	second = "http://localhost:6283"
	secret = "tau.laptop.SYNTHETIC-ONLY"
)

type tokens struct {
	values map[[2]string]string
	fail   error
	calls  int
}

func (t *tokens) Load(service, account string) (string, error) {
	t.calls++
	if t.fail != nil {
		return "", t.fail
	}
	if s, ok := t.values[[2]string{service, account}]; ok {
		return s, nil
	}
	return "", fs.ErrNotExist
}

func (t *tokens) Save(service, account, value string) error {
	t.calls++
	if t.fail != nil {
		return t.fail
	}
	if t.values == nil {
		t.values = make(map[[2]string]string)
	}
	t.values[[2]string{service, account}] = value
	return nil
}

func (t *tokens) Delete(service, account string) error {
	t.calls++
	if t.fail != nil {
		return t.fail
	}
	delete(t.values, [2]string{service, account})
	return nil
}

func must[T any](t *testing.T, v T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func privateRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	check(t, os.Chmod(root, 0700))
	return root
}

func open(t *testing.T, root string, a local.Tokens) local.Profile {
	t.Helper()
	t.Setenv("TAU_TOKEN_DIR", "")
	p, err := local.Open(root, a)
	return must(t, p, err)
}

func remember(t *testing.T, p local.Profile, url string) local.Server {
	t.Helper()
	s, err := p.Remember(url, "laptop", secret)
	return must(t, s, err)
}

func current(t *testing.T, p local.Profile) local.Server {
	t.Helper()
	s, ok, err := p.Current()
	check(t, err)
	if !ok {
		t.Fatal("no saved server")
	}
	return s
}

func read(t *testing.T, s local.Server, name local.Document) []byte {
	t.Helper()
	b, err := s.Read(name)
	return must(t, b, err)
}

func file(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	return must(t, b, err)
}

func fixtureLocal(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	var f struct{ Local map[string]json.RawMessage }
	check(t, json.Unmarshal(design.Fixture, &f))
	return f.Local
}

func TestCanonicalURL(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{" HTTPS://EXAMPLE.Test:0443/api/// ", "https://example.test/api"},
		{"http://LOCALHOST:80/", "http://localhost"},
		{"http://[0:0:0:0:0:0:0:1]:6283/", "http://[::1]:6283"},
		{"https://example.test/A/%2F", "https://example.test/A/%2F"},
		{"http://example.test:6283", "http://example.test:6283"},
		{"", ""}, {"file:///tmp", ""}, {"http:///path", ""},
		{"https://user:password@example.test/", ""}, {"https://host?", ""},
		{"https://host/token#fragment", ""}, {"https://host#", ""},
		{"http://host:65536", ""}, {"http://host:", ""}, {"http://host:0", ""},
		{"http://[abc]", ""}, {"http://a:b:443", ""}, {"http://not a host", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := local.CanonicalURL(tc.input)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "password") {
				t.Fatal(err)
			}
		})
	}
}

func TestDefaultProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TAU_CLIENT_DIR", "")
	remember(t, open(t, "", &tokens{}), first)
	file(t, filepath.Join(home, ".config", "tau-go", "client.toml"))
	override := filepath.Join(home, "override")
	t.Setenv("TAU_CLIENT_DIR", override)
	remember(t, open(t, "", &tokens{}), second)
	file(t, filepath.Join(override, "client.toml"))
}

func TestPrivateEscapedPathsAndExactOutbox(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile")
	a := &tokens{}
	p := open(t, root, a)
	s := remember(t, p, "https://EXAMPLE.test/a/../A%2Fb/")
	got := s.URL()
	if got != "https://example.test/a/../A%2Fb" {
		t.Fatalf("server URL %q", got)
	}
	servers := filepath.Join(root, "servers")
	server := filepath.Join(servers, "https%3A%2F%2Fexample.test%2Fa%2F..%2F%41%252%46b")
	outbox := filepath.Join(server, "outbox.json")
	b := []byte("  [ { \"body\": \"<hi>\\u0026bye\", \"number\": 9007199254740993 } ]\n")
	check(t, s.Write(local.Outbox, b))
	other := remember(t, p, "https://example.test/a/../a%2Fb")
	if read(t, other, local.Outbox) != nil {
		t.Fatal("case-sensitive path reused outbox")
	}
	remember(t, p, s.URL())
	reopened := current(t, open(t, root, a))
	if got := read(t, reopened, local.Outbox); !bytes.Equal(got, b) {
		t.Fatalf("%q != %q", got, b)
	}
	if got := file(t, outbox); !bytes.Equal(got, b) {
		t.Fatalf("on disk: %q", got)
	}
	check(t, os.Chmod(outbox, 0644))
	check(t, reopened.Write(local.Outbox, b))
	check(t, p.EditSetting([]string{"motion"}, false))
	for path, mode := range map[string]fs.FileMode{
		root: 0700, servers: 0700, server: 0700,
		outbox: 0600, filepath.Join(root, "client.toml"): 0600, filepath.Join(root, "settings.toml"): 0600,
	} {
		info, err := os.Lstat(path)
		if got := must(t, info, err).Mode().Perm(); got != mode {
			t.Errorf("%s: mode %04o; want %04o", path, got, mode)
		}
	}
	if err := s.Write(local.Outbox, []byte("[broken")); err == nil {
		t.Fatal("malformed snapshot saved")
	}
	if got := file(t, outbox); !bytes.Equal(got, b) {
		t.Fatal("bad save changed the outbox")
	}
}

func TestRefuseUnsafeManagedPaths(t *testing.T) {
	for _, tc := range []struct {
		name     string
		relative []string
		link     bool
	}{
		{"server directory link", []string{"servers", "https%3A%2F%2Fexample.test"}, true},
		{"servers link", []string{"servers"}, true},
		{"outbox link", []string{"servers", "https%3A%2F%2Fexample.test", "outbox.json"}, true},
		{"outbox directory", []string{"servers", "https%3A%2F%2Fexample.test", "outbox.json"}, false},
		{"public server directory", []string{"servers", "https%3A%2F%2Fexample.test"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, outside := privateRoot(t), t.TempDir()
			s := remember(t, open(t, root, &tokens{}), first)
			path := filepath.Join(append([]string{root}, tc.relative...)...)
			check(t, os.MkdirAll(filepath.Dir(path), 0700))
			sentinel := filepath.Join(outside, "outbox.json")
			check(t, os.WriteFile(sentinel, []byte("[]"), 0600))
			if tc.link {
				target := outside
				if filepath.Ext(path) == ".json" {
					target = sentinel
				}
				check(t, os.Symlink(target, path))
			} else {
				check(t, os.Mkdir(path, 0700))
				if tc.name == "public server directory" {
					check(t, os.Chmod(path, 0755))
				}
			}
			if _, err := s.Read(local.Outbox); err == nil {
				t.Fatal("unsafe path read as valid or missing")
			}
			if err := s.Write(local.Outbox, []byte("[1]")); err == nil {
				t.Fatal("unsafe path written")
			}
			if string(file(t, sentinel)) != "[]" {
				t.Fatal("outside file was changed")
			}
			if err := s.Write(local.Document("../settings.toml"), []byte("{}")); err == nil {
				t.Fatal("invalid document accepted")
			}
		})
	}
}

// FC10: this tests only the local credential boundary, not HTTP warnings or UI.
func TestFC10TokenOnlyInAdapter(t *testing.T) {
	a := &tokens{}
	root := privateRoot(t)
	p := open(t, root, a)
	s := remember(t, p, " HTTPS://EXAMPLE.test:443/ ")
	if s.URL() != first || s.Device() != "laptop" {
		t.Fatalf("URL %s device %s", s.URL(), s.Device())
	}
	if got := a.values[[2]string{"tau-go https://example.test", "device token"}]; got != secret {
		t.Fatal("wrong token item")
	}
	got, err := current(t, open(t, root, a)).Token()
	if must(t, got, err) != secret {
		t.Fatal("credential not restored")
	}
	// Also inspect the profile after failed OS operations: none may spill to disk.
	t.Cleanup(func() {
		check(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && bytes.Contains(file(t, path), []byte(secret)) {
				t.Errorf("%s contains token", path)
			}
			return err
		}))
	})
	if _, err := local.Open(root, nil); err == nil {
		t.Fatal("profile without override accepted a missing adapter")
	}
	a.fail = errors.New("adapter included " + secret)
	_, err = s.Token()
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("unsafe load error: %v", err)
	}
	_, err = p.Remember(second, "laptop", secret)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("unsafe save error: %v", err)
	}
	if current(t, p).URL() != first {
		t.Fatal("failed save changed the current server")
	}
	err = s.Forget()
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("unsafe delete error: %v", err)
	}
	if current(t, p).URL() != first {
		t.Fatal("failed forget changed the current server")
	}
}

// FT13: storage round trips and deletion boundaries only.
func TestFT13LocalStateParity(t *testing.T) {
	f := fixtureLocal(t)
	for _, mode := range []string{"disk", "memory"} {
		t.Run(mode, func(t *testing.T) {
			a := &tokens{}
			root := privateRoot(t)
			p := local.Memory()
			if mode == "disk" {
				p = open(t, root, a)
			}
			s := remember(t, p, first)
			docs := map[local.Document][]byte{
				local.Metrics: f["metrics"], local.Places: f["places"],
				local.Notes: f["noteDrafts"], local.ComposerDrafts: f["composerDrafts"],
				local.Home:      []byte(`{"hiddenFaults":[],"hiddenFailedRuns":[]}`),
				local.Workspace: f["openItems"], local.Start: []byte(`{"lastProject":"render-core"}`),
				local.Outbox: f["outbox"], local.Jumps: []byte("[]"), local.Labels: f["firstInput"],
			}
			for key, b := range docs {
				check(t, s.Write(key, b))
			}
			check(t, p.EditSetting([]string{"theme"}, "ember-light"))
			if mode == "disk" {
				p = open(t, root, a)
			}
			s = current(t, p)
			for key, want := range docs {
				got := read(t, s, key)
				if !bytes.Equal(got, want) {
					t.Errorf("%s: got %s, want %s", key, got, want)
				}
			}
			b := bytes.Clone(f["metrics"])
			check(t, s.Write(local.Metrics, b))
			b[0] = 'x'
			read(t, s, local.Metrics)[0] = 'y'
			if !bytes.Equal(read(t, s, local.Metrics), f["metrics"]) {
				t.Fatal("snapshot aliased caller bytes")
			}
			other := remember(t, p, second)
			if read(t, other, local.Metrics) != nil {
				t.Fatal("other server inherited pins")
			}
			emptyPins := []byte(`{"pins":[],"unpinned":null}`)
			check(t, other.Write(local.Metrics, emptyPins))
			check(t, s.Forget())
			check(t, s.Forget()) // idempotent
			if current(t, p).URL() != second || !bytes.Equal(read(t, other, local.Metrics), emptyPins) {
				t.Fatal("forgot the other server")
			}
			if mode == "disk" {
				if _, err := os.Stat(filepath.Join(root, "servers", "https%3A%2F%2Fexample.test")); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("forgotten directory: %v", err)
				}
			}
			for key := range docs {
				if read(t, s, key) != nil {
					t.Errorf("%s survived forget", key)
				}
			}
			if _, err := s.Token(); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("forgotten token: %v", err)
			}
			if value, err := other.Token(); err != nil || value != secret {
				t.Fatalf("other token lost: %v", err)
			}
			settings, err := p.Settings()
			if must(t, settings, err).Values["theme"] != "ember-light" {
				t.Fatal("forgot global settings")
			}
			check(t, other.Forget())
			if _, ok, err := p.Current(); ok || err != nil {
				t.Fatalf("current after forget: ok=%v err=%v", ok, err)
			}
		})
	}
}

// FM11: closing and reopening an item changes the workspace, not its drafts.
func TestFM11_ClosingItemsKeepsDrafts(t *testing.T) {
	root, a := privateRoot(t), &tokens{}
	s := remember(t, open(t, root, a), first)
	workspace := fixtureLocal(t)["openItems"]
	notes := []byte(`{"render-core/w1:3:design#2":[{"text":"Keep my review."}]}`)
	composer := []byte(`{"notes-cli/4":"Keep my reply."}`)
	check(t, s.Write(local.Workspace, workspace))
	check(t, s.Write(local.Notes, notes))
	check(t, s.Write(local.ComposerDrafts, composer))
	closed := []byte(`{"groups":[]}`)
	check(t, s.Write(local.Workspace, closed))
	s = current(t, open(t, root, a))
	if !bytes.Equal(read(t, s, local.Workspace), closed) {
		t.Fatal("closed workspace not restored")
	}
	check(t, s.Write(local.Workspace, workspace))
	if !bytes.Equal(read(t, s, local.Notes), notes) {
		t.Fatal("closing the decision lost its notes")
	}
	if !bytes.Equal(read(t, s, local.ComposerDrafts), composer) {
		t.Fatal("closing the conversation lost its composer draft")
	}
}

func TestFT13RefuseUnreadableMetrics(t *testing.T) {
	for _, original := range []string{"{broken", "[]", "{}", `{"pins":[17]}`, `{"pins":null}`, "directory"} {
		t.Run(original, func(t *testing.T) {
			root := privateRoot(t)
			s := remember(t, open(t, root, &tokens{}), first)
			dir := filepath.Join(root, "servers", "https%3A%2F%2Fexample.test")
			check(t, os.MkdirAll(dir, 0700))
			path := filepath.Join(dir, "metrics.json")
			if original == "directory" {
				check(t, os.Mkdir(path, 0700))
			} else {
				check(t, os.WriteFile(path, []byte(original), 0600))
			}
			if _, err := s.Read(local.Metrics); err == nil {
				t.Fatal("unreadable pins looked absent or valid")
			}
			if err := s.Write(local.Metrics, []byte(`{"pins":[]}`)); err == nil {
				t.Fatal("overwrote unreadable pins")
			}
			if original == "directory" {
				info, err := os.Stat(path)
				if !must(t, info, err).IsDir() {
					t.Fatal("replaced directory")
				}
			} else if string(file(t, path)) != original {
				t.Fatal("invalid file was changed")
			}
		})
	}
}

func TestOptionalMetricFields(t *testing.T) {
	s := remember(t, local.Memory(), first)
	b := []byte(`{"pins":[{"project":"notes-cli","metric":"pi.ai.tokens"}]}`)
	check(t, s.Write(local.Metrics, b))
	if !bytes.Equal(read(t, s, local.Metrics), b) {
		t.Fatal("legacy pin not preserved")
	}
}

func TestInvalidConfigAndSettings(t *testing.T) {
	for _, name := range []string{"client.toml", "settings.toml"} {
		for _, old := range []string{"theme = [", "directory", "link"} {
			t.Run(fmt.Sprintf("%s/%s", name, old), func(t *testing.T) {
				a := &tokens{}
				root := privateRoot(t)
				p := open(t, root, a)
				path := filepath.Join(root, name)
				source := filepath.Join(t.TempDir(), "not-in-profile")
				switch old {
				case "directory":
					check(t, os.Mkdir(path, 0700))
				case "link":
					check(t, os.WriteFile(source, []byte("# original\n"), 0600))
					check(t, os.Symlink(source, path))
				default:
					check(t, os.WriteFile(path, []byte(old), 0600))
				}
				if name == "client.toml" {
					if _, _, err := p.Current(); err == nil {
						t.Fatal("invalid config looked absent")
					}
					if _, err := p.Remember(first, "laptop", secret); err == nil {
						t.Fatal("invalid config overwritten")
					}
					if a.calls != 0 {
						t.Fatal("adapter called on invalid config")
					}
				} else {
					if _, err := p.Settings(); err == nil {
						t.Fatal("invalid settings looked absent")
					}
					if err := p.EditSetting([]string{"motion"}, false); err == nil {
						t.Fatal("invalid settings overwritten")
					}
				}
				switch old {
				case "directory":
					info, err := os.Stat(path)
					if !must(t, info, err).IsDir() {
						t.Fatal("directory changed")
					}
				case "link":
					target, err := os.Readlink(path)
					if must(t, target, err) != source || string(file(t, source)) != "# original\n" {
						t.Fatal("link or target changed")
					}
				default:
					if string(file(t, path)) != old {
						t.Fatal("invalid bytes changed")
					}
				}
			})
		}
	}
}

func TestConfigEditsPreserveUnrelatedSource(t *testing.T) {
	root := privateRoot(t)
	p := open(t, root, &tokens{})
	path := filepath.Join(root, "client.toml")
	old := "# device file\nserver = 'https://example.test' # address\ndevice = 'old'\ntheme = 'ember' # legacy\n\n[future]\n owner = 'not ours'\n"
	check(t, os.WriteFile(path, []byte(old), 0600))
	s := remember(t, p, second)
	got := string(file(t, path))
	for _, keep := range []string{"# device file\n", " # address\n", "theme = 'ember' # legacy\n\n[future]\n owner = 'not ours'\n"} {
		if !strings.Contains(got, keep) {
			t.Errorf("lost %q in %q", keep, got)
		}
	}
	check(t, s.Forget())
	got = string(file(t, path))
	if strings.Contains(got, second) || strings.Contains(got, "laptop") || !strings.Contains(got, "theme = 'ember' # legacy\n\n[future]\n owner = 'not ours'\n") {
		t.Fatalf("forget changed the wrong fields: %q", got)
	}
}
