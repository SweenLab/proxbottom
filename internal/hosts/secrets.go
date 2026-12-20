package hosts

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

const masterSize = 32

// The master key is kept separately from SQLite. A full data volume backup
// includes both the key and ciphertext; protect it as a credential backup.
func masterKey(dir string, create bool) ([]byte, error) {
	path := filepath.Join(dir, "master.key")
	key, err := readPrivateFile(path, masterSize)
	if err == nil {
		if len(key) != masterSize {
			return nil, errors.New("invalid credential master key")
		}
		return key, nil
	}
	if !create || !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("credential master key unavailable")
	}
	// Never silently replace a missing master key when credentials already exist.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".enc" {
			// Another enrollment may just have published the master key.
			if _, err := os.Stat(path); err == nil {
				return masterKey(dir, false)
			}
			return nil, errors.New("credential master key is missing; restore the original key")
		}
	}
	key = make([]byte, masterSize)
	defer clear(key)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// Publish only a fully written private key; simultaneous enrollments
	// will use the key the first writer published.
	f, err := os.CreateTemp(dir, ".master-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(key)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return nil, errors.New("could not persist credential master key")
	}
	if err := os.Link(f.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return masterKey(dir, false)
}

func aeadFor(dir string, create bool) (cipher.AEAD, error) {
	key, err := masterKey(dir, create)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func aad(h Host) []byte {
	return []byte("dockbottom-v1:" + h.ID + ":" + h.Auth + ":" + h.Address + ":" + strconv.Itoa(h.Port) + ":" + h.Username + ":" + h.Fingerprint)
}

func (s Store) writeSecret(h Host, secret []byte) (string, error) {
	dir, err := s.secretDir(true)
	if err != nil {
		return "", err
	}
	aead, err := aeadFor(dir, true)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	encrypted := aead.Seal(nonce, nonce, secret, aad(h))
	filename := filepath.Join(dir, h.ID+".enc")
	f, err := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(encrypted)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(filename)
		return "", errors.New("could not persist encrypted credential")
	}
	return filename, nil
}

func (s Store) readSecret(h Host) ([]byte, error) {
	if !keyIDPattern.MatchString(h.ID) {
		return nil, errors.New("invalid credential ID")
	}
	dir, err := s.secretDir(false)
	if err != nil {
		return nil, err
	}
	encrypted, err := readPrivateFile(filepath.Join(dir, h.ID+".enc"), 16384)
	if err != nil {
		return nil, errors.New("encrypted credential unavailable")
	}
	aead, err := aeadFor(dir, false)
	if err != nil {
		return nil, err
	}
	if len(encrypted) < aead.NonceSize()+aead.Overhead() {
		return nil, errors.New("invalid encrypted credential")
	}
	secret, err := aead.Open(nil, encrypted[:aead.NonceSize()], encrypted[aead.NonceSize():], aad(h))
	if err != nil {
		return nil, errors.New("credential authentication failed")
	}
	return secret, nil
}
