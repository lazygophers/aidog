package main

// The secret key of `tauri signer generate` (rsign2 / minisign format).

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/scrypt"
)

var errKey = errors.New("not a minisign private key")

// parseKey reads the key file content, either as is or wrapped in base64 (the Tauri secret).
func parseKey(text, password string) (id [8]byte, key ed25519.PrivateKey, err error) {
	text = strings.TrimSpace(text)
	if b, err := base64.StdEncoding.DecodeString(text); err == nil {
		text = strings.TrimSpace(string(b))
	}
	lines := strings.Split(text, "\n")
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[len(lines)-1]))
	// algorithm(2) kdf(2) checksum(2) salt(32) opslimit(8) memlimit(8) keynum(8) secret(64) checksum(32)
	if err != nil || len(b) != 158 || string(b[:2]) != "Ed" || string(b[4:6]) != "B2" {
		return id, nil, errKey
	}
	body := b[54:]
	switch string(b[2:4]) {
	case "Sc":
		n, r, p := scryptParams(binary.LittleEndian.Uint64(b[38:]), binary.LittleEndian.Uint64(b[46:]))
		mask, err := scrypt.Key([]byte(password), b[6:38], n, r, p, len(body))
		if err != nil {
			return id, nil, err
		}
		for i := range body {
			body[i] ^= mask[i]
		}
	case "\x00\x00":
	default:
		return id, nil, errKey
	}
	copy(id[:], body)
	sk := body[8:72]
	sum := blake2b.Sum256(bytes.Join([][]byte{b[:2], id[:], sk}, nil))
	if !bytes.Equal(sum[:], body[72:]) {
		return id, nil, errors.New("wrong password for the private key")
	}
	return id, ed25519.PrivateKey(sk), nil
}

// scryptParams is libsodium's pickparams for crypto_pwhash_scryptsalsa208sha256, which derives the
// scrypt cost from the two limits stored in the key.
func scryptParams(opslimit, memlimit uint64) (n, r, p int) {
	opslimit = max(opslimit, 32768)
	logN := func(maxN uint64) int {
		log := 1
		for log < 63 && uint64(1)<<log <= maxN/2 {
			log++
		}
		return log
	}
	r = 8
	if opslimit < memlimit/32 {
		return 1 << logN(opslimit/32), r, 1
	}
	log := logN(memlimit / (8 * 128))
	maxrp := min(opslimit/4>>log, 0x3fffffff)
	return 1 << log, r, int(maxrp) / r
}
