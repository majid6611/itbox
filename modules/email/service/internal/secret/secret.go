// Package secret encrypts mail passwords and the provider's API key before
// they reach the database. The key lives in its own volume, outside both the
// database and its backups.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

type Box struct{ aead cipher.AEAD }

// Load reads the key from file, making a new one the first time.
func Load(file string) (*Box, error) {
	key, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		key = make([]byte, 32)
		rand.Read(key)
		err = os.WriteFile(file, key, 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("secret key: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("secret key: %s is damaged", file)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead}, nil
}

// Seal encrypts value. It can only be opened again for the same owner, so a
// ciphertext copied onto another person's row is useless.
func (b *Box) Seal(value, owner string) string {
	return base64.StdEncoding.EncodeToString(b.aead.Seal(nil, nil, []byte(value), []byte(owner)))
}

func (b *Box) Open(sealed, owner string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	out, err := b.aead.Open(nil, nil, raw, []byte(owner))
	return string(out), err
}
