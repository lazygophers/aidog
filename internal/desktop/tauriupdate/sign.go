// Package tauriupdate signs an update archive the way the Tauri updater of the old app verifies it:
// a prehashed minisign signature, base64 wrapped, which goes into latest.json as "signature".
//
// Key handling stays outside: the release step (ticket 42) passes a crypto.Signer it loaded from the
// Tauri key, together with that key's 8 byte id. Nothing here reads or makes a key.
package tauriupdate

import (
	"crypto"
	"encoding/base64"

	"golang.org/x/crypto/blake2b"
)

// Sign returns the latest.json signature of data. s must be an Ed25519 signer.
func Sign(data []byte, keyID [8]byte, s crypto.Signer, trustedComment string) (string, error) {
	sum := blake2b.Sum512(data)
	sig, err := s.Sign(nil, sum[:], crypto.Hash(0))
	if err != nil {
		return "", err
	}
	global, err := s.Sign(nil, append(append([]byte{}, sig...), trustedComment...), crypto.Hash(0))
	if err != nil {
		return "", err
	}
	b64 := base64.StdEncoding.EncodeToString
	text := "untrusted comment: signature from tauri secret key\n" +
		b64(append(append([]byte("ED"), keyID[:]...), sig...)) + "\n" +
		"trusted comment: " + trustedComment + "\n" +
		b64(global) + "\n"
	return b64([]byte(text)), nil
}
