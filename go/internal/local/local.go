// Package local owns the device profile, per-server snapshots and token adapter.
// The app supplies the OS token adapter and runs token I/O off the UI thread.
package local

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// TokenAccount is the account in each service's token item.
const TokenAccount = "device token"

// Tokens is the app's secret-store adapter. Load reports fs.ErrNotExist for
// an absent token. Delete may report that error or succeed on an absent token.
type Tokens interface {
	Load(service, account string) (string, error)
	Save(service, account, token string) error
	Delete(service, account string) error
}

// Profile is the device's settings and current server selection. A profile
// has one writer; close its client before forgetting or changing servers.
type Profile struct {
	store  snapshots
	tokens Tokens
}

// Server is a handle to one server's documents and token, never the token itself.
type Server struct {
	profile Profile
	url     string
	device  string
}

func (s Server) URL() string { return s.url }

func (s Server) Device() string { return s.device }

// Open selects a disk profile without creating it or accessing its tokens.
// An empty dir uses TAU_CLIENT_DIR, then ~/.config/tau-go. A non-empty
// TAU_TOKEN_DIR selects private token files in place of the supplied adapter.
// Managed paths must not be symlinks; existing profile and token directories
// must already be private.
func Open(dir string, tokens Tokens) (Profile, error) {
	if tokenDir := os.Getenv("TAU_TOKEN_DIR"); tokenDir != "" {
		abs, err := filepath.Abs(tokenDir)
		if err != nil {
			return Profile{}, err
		}
		tokens = fileTokens(abs)
	} else if tokens == nil {
		return Profile{}, errors.New("local: missing token adapter")
	}
	if dir == "" {
		dir = os.Getenv("TAU_CLIENT_DIR")
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Profile{}, err
		}
		dir = filepath.Join(home, ".config", "tau-go")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Profile{}, err
	}
	return Profile{store: disk(abs), tokens: tokens}, nil
}

// Current reads client.toml, not the token store. ok is false only for an
// unpaired profile; unreadable or malformed config is an error.
func (p Profile) Current() (Server, bool, error) {
	s, _, err := p.selection()
	return s, s.url != "", err
}

// Remember saves credentials from a successful pairing and selects the server.
// It writes the token before publishing the selection. If publishing fails,
// the token is kept so a local save can be retried without pairing again.
func (p Profile) Remember(address, device, token string) (Server, error) {
	canonical, err := CanonicalURL(address)
	if err != nil {
		return Server{}, err
	}
	if !deviceName.MatchString(device) || token == "" {
		return Server{}, errors.New("local: invalid pairing credentials")
	}
	_, source, err := p.selection()
	if err != nil {
		return Server{}, err
	}
	next, err := editClient(source, canonical, device)
	if err != nil {
		return Server{}, err
	}
	s := Server{profile: p, url: canonical, device: device}
	if err := p.tokens.Save(s.service(), TokenAccount, token); err != nil {
		return Server{}, errors.New("local: cannot save device token")
	}
	if err := p.store.write("", "client.toml", []byte(next)); err != nil {
		return Server{}, err
	}
	return s, nil
}

// Token accesses the secret store synchronously. Call it off the UI thread.
func (s Server) Token() (string, error) {
	token, err := s.profile.tokens.Load(s.service(), TokenAccount)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && token == "") {
		return "", fs.ErrNotExist
	}
	if err != nil {
		// Adapter errors need not be safe to display.
		return "", errors.New("local: cannot load device token")
	}
	return token, nil
}

// Forget removes this server's token and state. It clears the profile
// selection only if it still points here. Close the client's writers first.
// The token adapter is synchronous; call Forget off the UI thread.
func (s Server) Forget() error {
	p := s.profile
	current, source, err := p.selection()
	if err != nil {
		return err
	}
	next := source
	if current.url == s.url {
		next, err = editClient(source, "", "")
		if err != nil {
			return err
		}
	}
	if err := p.tokens.Delete(s.service(), TokenAccount); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.New("local: cannot delete device token")
	}
	if err := p.store.remove(slug(s.url)); err != nil {
		return err
	}
	if next != source {
		return p.store.write("", "client.toml", []byte(next))
	}
	return nil
}

func (s Server) service() string { return "tau-go " + s.url }

var deviceName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func (p Profile) selection() (Server, string, error) {
	data, err := p.store.read("", "client.toml")
	if err != nil {
		return Server{}, "", err
	}
	source := string(data)
	doc, err := decodeTOML(source)
	if err != nil {
		return Server{}, "", errors.New("local: malformed client.toml")
	}
	if _, secret := doc["token"]; secret {
		return Server{}, "", errors.New("local: client.toml must not contain a token")
	}
	address, hasURL := doc["server"]
	device, hasDevice := doc["device"]
	if !hasURL && !hasDevice {
		return Server{}, source, nil
	}
	raw, urlOK := address.(string)
	name, deviceOK := device.(string)
	canonical, err := CanonicalURL(raw)
	if !urlOK || !deviceOK || err != nil || !deviceName.MatchString(name) {
		return Server{}, "", errors.New("local: invalid server or device in client.toml")
	}
	return Server{profile: p, url: canonical, device: name}, source, nil
}

func editClient(source, address, device string) (string, error) {
	var a, d any
	if address != "" {
		a, d = address, device
	}
	next, err := editTOML(source, []string{"server"}, a)
	if err == nil {
		next, err = editTOML(next, []string{"device"}, d)
	}
	if err != nil {
		return "", errors.New("local: cannot edit client.toml")
	}
	return next, nil
}

// CanonicalURL validates an HTTP(S) server address before pairing. It
// normalizes scheme, host, port and trailing slashes, retaining the proxy
// prefix and the distinction between escaped and literal path separators.
func CanonicalURL(address string) (string, error) {
	bad := errors.New("local: invalid HTTP(S) server address")
	address = strings.TrimSpace(address)
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(address, "#") {
		return "", bad
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return "", bad
		}
		host = "[" + ip.String() + "]"
	} else if strings.Contains(host, ":") {
		return "", bad
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if n == 0 || err != nil {
			return "", bad
		}
		if !(u.Scheme == "http" && n == 80 || u.Scheme == "https" && n == 443) {
			host += ":" + strconv.FormatUint(n, 10)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", bad
	}
	// URL.String escapes non-ASCII host bytes; use just its authority here, so
	// the validated, escaped path prefix can be carried over without re-encoding.
	authority := (&url.URL{Scheme: u.Scheme, Host: host}).String()
	path := strings.TrimRight(u.EscapedPath(), "/")
	canonical := authority + path
	if len(slug(canonical)) > 255 {
		return "", fmt.Errorf("%w: server directory name is too long", bad)
	}
	return canonical, nil
}

func slug(address string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(address) {
		c := address[i]
		// Escape uppercase as well: default macOS volumes case-fold names,
		// but a proxy's path can distinguish a lowercase and uppercase byte.
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}
