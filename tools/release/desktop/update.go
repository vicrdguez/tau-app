// update checks the output of the pinned MyGo CLI without the signing key.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "desktop:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("MYGO_UPDATER_PUBLIC_KEY")))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("invalid MYGO_UPDATER_PUBLIC_KEY")
	}
	switch {
	case len(args) == 2 && args[0] == "check-key":
		text, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		private, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text)))
		if err != nil || len(private) != ed25519.PrivateKeySize {
			return errors.New("invalid MYGO_UPDATER_PRIVATE_KEY")
		}
		// Re-derive the public key; Ed25519 private keys also carry a public
		// half, which must not be trusted without checking it against the seed.
		canonical := ed25519.NewKeyFromSeed(private[:ed25519.SeedSize])
		if !bytes.Equal(private, canonical) || !bytes.Equal(key, canonical.Public().(ed25519.PublicKey)) {
			return errors.New("MYGO_UPDATER_PRIVATE_KEY does not match MYGO_UPDATER_PUBLIC_KEY")
		}
		return nil
	case len(args) == 4 && args[0] == "verify":
		return verify(key, args[1], args[2], args[3])
	default:
		return errors.New("usage: update check-key KEY_FILE | update verify VERSION TARGET DIR")
	}
}

func verify(key ed25519.PublicKey, version, target, dir string) error {
	name := "tau-app-" + version + "-" + target + ".tar.gz"
	manifest, err := os.ReadFile(filepath.Join(dir, "update-"+target+".json"))
	if err != nil {
		return err
	}
	var m struct {
		Version   string            `json:"version"`
		URL       string            `json:"url"`
		Size      int64             `json:"size"`
		Signature string            `json:"signature"`
		Deltas    []json.RawMessage `json:"deltas"`
		Previous  []json.RawMessage `json:"previous"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return fmt.Errorf("%s manifest: %w", target, err)
	}
	if m.Version != version {
		return fmt.Errorf("%s manifest version does not match release", target)
	}
	const downloads = "https://github.com/vicrdguez/tau-app/releases/download/"
	if m.URL != downloads+url.PathEscape("v"+version)+"/"+url.PathEscape(name) {
		return fmt.Errorf("%s manifest url does not match archive", target)
	}
	if len(m.Deltas)+len(m.Previous) != 0 {
		return fmt.Errorf("%s manifest advertises unexpected deltas or previous archives", target)
	}
	archive, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer archive.Close()
	// MyGo signs the SHA-256 digest of the complete gzip file (not the
	// manifest). Check the manifest's target, version, URL and size separately.
	hash := sha256.New()
	size, err := io.Copy(hash, archive)
	if err != nil {
		return err
	}
	if size != m.Size || size <= 0 || size > 1<<30 {
		return fmt.Errorf("%s manifest size does not match a supported archive", target)
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil || !ed25519.Verify(key, hash.Sum(nil), sig) {
		return fmt.Errorf("%s archive signature does not match MYGO_UPDATER_PUBLIC_KEY", target)
	}
	return nil
}
