package db

// Cipher parameters, mirroring Rust aidog_db/src/sqlcipher.rs (ensure_cipher_params_uncached).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

type cipherConfig struct {
	PageSize int  `json:"page_size"`
	HmacOff  bool `json:"hmac_off"`
}

var defaultCipher = cipherConfig{PageSize: 16384, HmacOff: true}

func cipherConfigPath() (string, error) {
	home, ok := os.LookupEnv("HOME")
	if !ok {
		return "", errors.New("HOME not set for db cipher config")
	}
	return filepath.Join(home, ".aidog", "db-cipher.json"), nil
}

func readCipherConfig(path string) (cipherConfig, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return defaultCipher, nil
	}
	if err != nil {
		return cipherConfig{}, err
	}
	var raw struct {
		PageSize *int  `json:"page_size"`
		HmacOff  *bool `json:"hmac_off"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return cipherConfig{}, err
	}
	if raw.PageSize == nil || raw.HmacOff == nil || (*raw.PageSize != 4096 && *raw.PageSize != 16384) {
		return cipherConfig{}, errors.New("page_size must be 4096 or 16384, hmac_off a boolean")
	}
	return cipherConfig{*raw.PageSize, *raw.HmacOff}, nil
}

func writeCipherConfig(path string, c cipherConfig) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// saveCipherConfig only warns on failure, like Rust.
func saveCipherConfig(path string, c cipherConfig) {
	if err := writeCipherConfig(path, c); err != nil {
		slog.Warn("write db cipher config failed", "error", err)
	}
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func isPlaintext(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [16]byte
	_, err = io.ReadFull(f, head[:])
	return err == nil && string(head[:]) == "SQLite format 3\x00"
}

func probeCipher(path string, key []byte) (int, bool, error) {
	var last error
	for _, c := range []cipherConfig{{16384, false}, {4096, false}, {16384, true}, {4096, true}} {
		d, err := Open(path, key, c.PageSize, c.HmacOff)
		if err != nil {
			last = err
			continue
		}
		d.Close()
		return c.PageSize, c.HmacOff, nil
	}
	return 0, false, fmt.Errorf("sqlcipher probe %s: no known page size / HMAC combination decrypts it: %w", path, last)
}

// cipherParams returns the page size and HMAC switch to open path with. Under the migration
// lock it first recovers an interrupted rewrite, encrypts a plaintext database and rewrites
// one whose parameters differ from db-cipher.json.
func cipherParams(path, cfgPath string, key []byte) (int, bool, error) {
	unlock, err := lockMigration(filepath.Dir(cfgPath))
	if err != nil {
		return 0, false, err
	}
	defer unlock()
	if err := recoverDatabase(path, key); err != nil {
		return 0, false, err
	}
	want, cfgErr := readCipherConfig(cfgPath)
	if cfgErr != nil {
		slog.Warn("invalid DB cipher config", "path", cfgPath, "error", cfgErr)
	}
	if !isFile(path) {
		if cfgErr == nil {
			saveCipherConfig(cfgPath, want)
			return want.PageSize, want.HmacOff, nil
		}
		// Bad config: a new sidecar copies the parameters of an existing encrypted aidog.db.
		main := filepath.Join(filepath.Dir(path), "aidog.db")
		if main != path && isFile(main) && !isPlaintext(main) {
			return probeCipher(main, key)
		}
		return defaultCipher.PageSize, defaultCipher.HmacOff, nil
	}
	if isPlaintext(path) {
		if cfgErr != nil {
			return 0, false, fmt.Errorf("repair %s before encrypting %s: %w", cfgPath, path, cfgErr)
		}
		conn := oneConn(path, "")
		defer conn.Close()
		if err := rewrite(conn, path, path+".cipher-mig", key, nil, want); err != nil {
			return 0, false, fmt.Errorf("encrypt %s: %w", path, err)
		}
		saveCipherConfig(cfgPath, want)
		return want.PageSize, want.HmacOff, nil
	}
	page, hmacOff, err := probeCipher(path, key)
	if err != nil || cfgErr != nil {
		return page, hmacOff, err
	}
	have := cipherConfig{page, hmacOff}
	if have != want {
		conn, err := openWith(path, key, have)
		if err == nil {
			err = rewrite(conn, path, path+".cipher-mig2", key, &have, want)
			conn.Close()
		}
		if err != nil {
			slog.Warn("cipher params migration failed; keeping current database format", "path", path, "error", err)
			if err := recoverDatabase(path, key); err != nil {
				return 0, false, err
			}
			return probeCipher(path, key)
		}
	}
	saveCipherConfig(cfgPath, want)
	return want.PageSize, want.HmacOff, nil
}
