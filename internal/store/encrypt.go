package store

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/nacl/secretbox"
)

const (
	saltFile       = "store.salt"
	canaryFile     = "store.check"
	canaryContents = "rewind-key-check-v1"
	keyLen         = 32
	nonceLen       = 24
)

// ErrWrongPassphrase is returned when the provided passphrase cannot decrypt the store canary.
var ErrWrongPassphrase = errors.New("wrong passphrase or corrupted store")

// Encryptor provides authenticated symmetric encryption backed by NaCl secretbox.
type Encryptor struct {
	key [keyLen]byte
}

// NewEncryptor derives a 32-byte key using argon2id and verifies or initializes the key canary.
func NewEncryptor(dataDir, passphrase string) (*Encryptor, error) {
	if passphrase == "" {
		return nil, errors.New("passphrase must not be empty")
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	salt, err := loadOrCreateSalt(dataDir)
	if err != nil {
		return nil, fmt.Errorf("salt: %w", err)
	}

	raw := argon2.IDKey([]byte(passphrase), salt, 1, 64*1024, 4, keyLen)

	var key [keyLen]byte
	copy(key[:], raw)
	// Clear temporary derived slice from memory.
	clear(raw)

	enc := &Encryptor{key: key}
	if err := enc.verifyOrCreateCanary(dataDir); err != nil {
		return nil, err
	}

	return enc, nil
}

// Encrypt seals plaintext with a fresh random 24-byte nonce prepended to the ciphertext.
func (e *Encryptor) Encrypt(plaintext []byte) ([]byte, error) {
	var nonce [nonceLen]byte
	if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}

	encrypted := secretbox.Seal(nonce[:], plaintext, &nonce, &e.key)
	return encrypted, nil
}

// Decrypt opens ciphertext produced by Encrypt.
func (e *Encryptor) Decrypt(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < nonceLen+secretbox.Overhead {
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

// Zero clears the derived encryption key from memory.
func (e *Encryptor) Zero() {
	clear(e.key[:])
}

func (e *Encryptor) verifyOrCreateCanary(dataDir string) error {
	path := filepath.Join(dataDir, canaryFile)
	data, err := os.ReadFile(path)
	if err == nil {
		got, decErr := e.Decrypt(data)
		if decErr != nil || !bytes.Equal(got, []byte(canaryContents)) {
			return ErrWrongPassphrase
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read canary: %w", err)
	}

	sealed, err := e.Encrypt([]byte(canaryContents))
	if err != nil {
		return fmt.Errorf("encrypt canary: %w", err)
	}
	if err := writeFileAtomic(path, sealed, 0600); err != nil {
		return fmt.Errorf("write canary: %w", err)
	}
	return nil
}

func loadOrCreateSalt(dataDir string) ([]byte, error) {
	path := filepath.Join(dataDir, saltFile)

	data, err := os.ReadFile(path)
	if err == nil {
		if len(data) != 32 {
			return nil, fmt.Errorf("invalid salt length: %d", len(data))
		}
		return data, nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read salt: %w", err)
	}

	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}

	if err := writeFileAtomic(path, salt, 0600); err != nil {
		return nil, fmt.Errorf("write salt: %w", err)
	}

	return salt, nil
}

// writeFileAtomic writes data to a temporary sibling file, fsyncs it, and renames it into place.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".rewind-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}
