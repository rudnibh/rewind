package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/nacl/secretbox"
)

const saltFile = "store.salt"

const (
	keyLen   = 32
	nonceLen = 24
)

type Encryptor struct {
	key [keyLen]byte
}

func NewEncryptor(dataDir, passphrase string) (*Encryptor, error) {
	salt, err := loadOrCreateSalt(dataDir)
	if err != nil {
		return nil, fmt.Errorf("salt: %w", err)
	}

	raw := argon2.IDKey([]byte(passphrase), salt, 1, 64*1024, 4, keyLen)

	var key [keyLen]byte
	copy(key[:], raw)

	return &Encryptor{key: key}, nil
}

func (e *Encryptor) Encrypt(plaintext []byte) ([]byte, error) {
	var nonce [nonceLen]byte
	if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}

	encrypted := secretbox.Seal(nonce[:], plaintext, &nonce, &e.key)
	return encrypted, nil
}

func (e *Encryptor) Decrypt(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < nonceLen {
		return nil, errors.New("ciphertext too short")
	}

	var nonce [nonceLen]byte
	copy(nonce[:], ciphertext[:nonceLen])

	plaintext, ok := secretbox.Open(nil, ciphertext[nonceLen:], &nonce, &e.key)
	if !ok {
		return nil, errors.New("decryption failed: wrong key or corrupt data")
	}

	return plaintext, nil
}

func loadOrCreateSalt(dataDir string) ([]byte, error) {
	path := dataDir + "/" + saltFile

	data, err := os.ReadFile(path)
	if err == nil {
		return data, nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read salt: %w", err)
	}

	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}

	if err := os.WriteFile(path, salt, 0600); err != nil {
		return nil, fmt.Errorf("write salt: %w", err)
	}

	return salt, nil
}
