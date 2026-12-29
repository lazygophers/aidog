package db

// Master key and enc1: column encryption, compatible with data written by 0.1.22.
//
// Key lookup order:
//
//	step | source                                          | Go here
//	-----+-------------------------------------------------+-----------------------------------------
//	 1   | env AIDOG_DB_MASTER_KEY_FILE (create if absent) | same
//	 2   | $TMPDIR/aidog-db-test-master.key, debug build   | only under `go test` (testing.Testing)
//	 3   | $HOME/.aidog/master.key                         | same, HOME only
//	 4   | keychain aidog / db-master-key (base64),        | same; entry is kept, never written
//	     | exported to the file of step 3                  |
//	 5   | no entry: new random key, written to the file   | same
//	     | keychain read error: fail, generate nothing     | same

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/db/keychain"
)

const (
	encPrefix = "enc1:"
	nonceLen  = 12
	keyLen    = 32
)

// Tests see an empty keychain: they must never touch the real one, and CI machines have none.
var keychainGet = func() (string, bool, error) {
	if testing.Testing() {
		return "", false, nil
	}
	return keychain.Get()
}

func resolveMasterKey() ([]byte, error) {
	if p, ok := os.LookupEnv("AIDOG_DB_MASTER_KEY_FILE"); ok {
		if exists(p) {
			return loadKeyFile(p)
		}
		return createKeyFile(p, newKey())
	}
	if testing.Testing() {
		if p := filepath.Join(os.TempDir(), "aidog-db-test-master.key"); isFile(p) {
			return loadKeyFile(p)
		}
	}
	home, ok := os.LookupEnv("HOME")
	if !ok {
		return nil, errors.New("master key unavailable: HOME not set for fallback key file")
	}
	path := filepath.Join(home, ".aidog", "master.key")
	if exists(path) {
		return loadKeyFile(path)
	}
	b64, found, err := keychainGet()
	if err != nil {
		return nil, fmt.Errorf("master key unavailable: keychain read failed (%w); no key file at %s", err, path)
	}
	if !found {
		return installKeyFile(path, newKey())
	}
	k, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("master key in keychain not valid base64: %w", err)
	}
	if len(k) != keyLen {
		return nil, fmt.Errorf("master key in keychain must be exactly %d bytes, got %d", keyLen, len(k))
	}
	k, err = installKeyFile(path, k)
	if err == nil {
		slog.Info("master key exported from keychain to key file", "path", path)
	}
	return k, err
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func newKey() []byte {
	k := make([]byte, keyLen)
	rand.Read(k) // never fails since Go 1.24
	return k
}

func loadKeyFile(p string) ([]byte, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("master key file %s unreadable: %w", p, err)
	}
	if len(b) != keyLen {
		return nil, fmt.Errorf("master key file %s must be exactly %d bytes, got %d", p, keyLen, len(b))
	}
	return b, nil
}

func createKeyFile(p string, k []byte) ([]byte, error) {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("master key file %s not creatable: %w", p, err)
	}
	_, err = f.Write(k)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, fmt.Errorf("master key file %s not writable: %w", p, err)
	}
	return k, nil
}

// installKeyFile: losing a concurrent first create means using the winner's key.
func installKeyFile(p string, k []byte) ([]byte, error) {
	made, err := createKeyFile(p, k)
	if errors.Is(err, fs.ErrExist) {
		return loadKeyFile(p)
	}
	return made, err
}

func (d *DB) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(d.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encryptWithNonce(g cipher.AEAD, nonce []byte, plain string) string {
	buf := append([]byte(nil), nonce...)
	return encPrefix + base64.StdEncoding.EncodeToString(g.Seal(buf, nonce, []byte(plain), nil))
}

// EncryptField returns "enc1:" + base64(nonce || ciphertext+tag). Empty and already
// encrypted values are returned unchanged.
func (d *DB) EncryptField(plain string) (string, error) {
	if plain == "" || strings.HasPrefix(plain, encPrefix) {
		return plain, nil
	}
	g, err := d.gcm()
	if err != nil {
		return "", err
	}
	return encryptWithNonce(g, newKey()[:nonceLen], plain), nil
}

// DecryptField reverses EncryptField; values without the prefix are legacy plaintext.
func (d *DB) DecryptField(stored string) (string, error) {
	b64, ok := strings.CutPrefix(stored, encPrefix)
	if !ok {
		return stored, nil
	}
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", fmt.Errorf("encrypted field not valid base64: %w", err)
	}
	if len(b) <= nonceLen {
		return "", errors.New("encrypted field too short")
	}
	g, err := d.gcm()
	if err != nil {
		return "", err
	}
	pt, err := g.Open(nil, b[:nonceLen], b[nonceLen:], nil)
	if err != nil {
		return "", errors.New("decrypt failed: master key mismatch or ciphertext corrupted")
	}
	if !utf8.Valid(pt) {
		return "", errors.New("decrypt failed: plaintext not UTF-8")
	}
	return string(pt), nil
}
