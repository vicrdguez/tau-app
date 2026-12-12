package app

import (
	"errors"
	"io/fs"

	"github.com/egoist/mygo"

	"tau/go/internal/local"
)

// These calls are synchronous, and must be made only by a worker. In
// particular mygo.Secrets would pump events if called on the main thread.
type keychainTokens struct{}

var _ local.Tokens = keychainTokens{}

func (keychainTokens) Load(service, account string) (string, error) {
	value, err := mygo.Secrets.Service(service).Get(account)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return "", fs.ErrNotExist
	}
	return string(value), err
}

func (keychainTokens) Save(service, account, token string) error {
	return mygo.Secrets.Service(service).Set(account, []byte(token))
}

func (keychainTokens) Delete(service, account string) error {
	err := mygo.Secrets.Service(service).Delete(account)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return fs.ErrNotExist
	}
	return err
}
