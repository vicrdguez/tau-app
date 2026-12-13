package local

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// fileTokens uses a dedicated private directory, only for TAU_TOKEN_DIR.
type fileTokens disk

// The same service and account used by the OS adapter identify the file.
// Hash the pair to keep the name bounded even for long server URLs.
func tokenFile(service, account string) string {
	sum := sha256.Sum256([]byte(service + "\x00" + account))
	return hex.EncodeToString(sum[:])
}

func (f fileTokens) Load(service, account string) (string, error) {
	data, err := disk(f).read("", tokenFile(service, account))
	if err == nil && data == nil {
		return "", fs.ErrNotExist
	}
	return string(data), err
}

func (f fileTokens) Save(service, account, token string) error {
	return disk(f).write("", tokenFile(service, account), []byte(token))
}

func (f fileTokens) Delete(service, account string) error {
	dir, err := disk(f).directory("", false)
	if err == nil {
		err = os.Remove(filepath.Join(dir, tokenFile(service, account)))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncDir(dir)
}
