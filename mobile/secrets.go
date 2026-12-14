package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"tau/internal/local"
)

func openPhoneProfile(userData string, tokens local.Tokens) (local.Profile, error) {
	if !filepath.IsAbs(userData) || os.Getenv("TAU_TOKEN_DIR") != "" {
		// local.Open's token-file override is for desktop. Fail closed rather
		// than let it bypass the phone's secret adapter.
		return local.Profile{}, errors.New("phone profile requires private app data and the system secret store")
	}
	return local.Open(filepath.Join(userData, "phone-profile"), tokens)
}

type phoneSecrets struct{}

var _ local.Tokens = phoneSecrets{}

// Use mygo's app-specific namespace (including the development app suffix).
// Hash local's service/account pair to keep addresses out of secret names.
func phoneSecretKey(service, account string) string {
	return fmt.Sprintf("tau-phone-%x", sha256.Sum256([]byte(service+"\x00"+account)))
}

func (phoneSecrets) Load(service, account string) (string, error) {
	b, err := mygo.Secrets.Get(phoneSecretKey(service, account))
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return "", fs.ErrNotExist
	}
	return string(b), err
}

func (phoneSecrets) Save(service, account, token string) error {
	return mygo.Secrets.Set(phoneSecretKey(service, account), []byte(token))
}

func (phoneSecrets) Delete(service, account string) error {
	return mygo.Secrets.Delete(phoneSecretKey(service, account))
}
