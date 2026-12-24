package backup

// The .aidogx container, as Rust gateway/import_export/container.rs:
// ADGX, version, flags, nonce and key lengths, key XOR pad, nonce, length, AES-256-GCM, HMAC-SHA256.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
)

const header = "ADGX\x01\x00\x0c\x20"

var (
	pad     = sha256.Sum256([]byte("ADGX\x01aidog-salt-v1"))
	hmacKey = sha256.Sum256(append(pad[:], "hmac-v1"...))
)

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encrypt(plain []byte) ([]byte, error) {
	secret := make([]byte, 32+12)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	key, nonce := secret[:32], secret[32:]
	g, err := gcm(key)
	if err != nil {
		return nil, err
	}
	sealed := g.Seal(nil, nonce, plain, nil)
	out := []byte(header)
	for i, k := range key {
		out = append(out, k^pad[i])
	}
	out = append(out, nonce...)
	out = binary.LittleEndian.AppendUint64(out, uint64(len(sealed)))
	out = append(out, sealed...)
	mac := hmac.New(sha256.New, hmacKey[:])
	mac.Write(out)
	return mac.Sum(out), nil
}
