package plugin

// Minisign verification (Rust aidog_plugin signature.rs, minisign-verify). Only public keys here.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/blake2b"
)

// OfficialPublicKeyB64 is the updater's public key; official packages are signed with it.
const OfficialPublicKeyB64 = "dW50cnVzdGVkIGNvbW1lbnQ6IG1pbmlzaWduIHB1YmxpYyBrZXk6IDMyMjQ0QTA3QzkxMzY2RUUKUldUdVpoUEpCMG9rTW9DekF0aytXYUcyaDM0cWV0cS9kbXlJdDh1S0JiMzByNmVxNTdmMzVpSXEK"

const (
	packageFile = "package.json"
	sigFile     = "package.sig"
)

// PublicKey is a minisign public key.
type PublicKey struct {
	id  [8]byte
	key ed25519.PublicKey
}

// keyFromLine reads the base64 key line of a .pub file.
func keyFromLine(line string) (PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(line)
	if err != nil || len(b) != 42 || string(b[:2]) != "Ed" {
		return PublicKey{}, errors.New("The provided public key is invalid")
	}
	k := PublicKey{key: ed25519.PublicKey(b[10:])}
	copy(k.id[:], b[2:10])
	return k, nil
}

// looseB64 skips padding and line breaks, as the Rust decoder does.
func looseB64(s string) ([]byte, bool) {
	s = strings.NewReplacer("=", "", "\n", "", "\r", "").Replace(s)
	if len(s)%4 == 1 {
		s = s[:len(s)-1]
	}
	b, err := base64.RawStdEncoding.DecodeString(s)
	return b, err == nil
}

func keyLine(b64 string) (string, error) {
	bad := func(m string) (string, error) { return "", errors.New("官方公钥解不开：" + m) }
	b, ok := looseB64(b64)
	if !ok {
		return bad("not valid base64")
	}
	if !utf8.Valid(b) {
		return bad("not valid utf8")
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSuffix(l, "\r")
		if !strings.HasPrefix(l, "untrusted comment:") && strings.TrimSpace(l) != "" {
			return strings.TrimSpace(l), nil
		}
	}
	return bad("missing key line")
}

// PublicKeyFromB64 decodes the base64 of a whole .pub file.
func PublicKeyFromB64(b64 string) (PublicKey, error) {
	line, err := keyLine(b64)
	if err != nil {
		return PublicKey{}, err
	}
	k, err := keyFromLine(line)
	if err != nil {
		return k, errors.New("官方公钥解不开：" + err.Error())
	}
	return k, nil
}

// OfficialPublicKey is the compiled-in key.
func OfficialPublicKey() (PublicKey, error) { return PublicKeyFromB64(OfficialPublicKeyB64) }

// decodePublicKey reads a key file or a bare key line.
func decodePublicKey(text string) (PublicKey, error) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > 1 {
		return keyFromLine(strings.TrimSpace(lines[1]))
	}
	return keyFromLine(strings.TrimSpace(lines[0]))
}

// fingerprint is the first 16 hex digits of the SHA-256 of the raw key.
func fingerprint(b64 string) (string, error) {
	line, err := keyLine(b64)
	if err != nil {
		return "", err
	}
	blob, ok := looseB64(line)
	if !ok {
		return "", errors.New("官方公钥解不开：key line not valid base64")
	}
	sum := sha256.Sum256(blob[max(len(blob)-32, 0):])
	return hex.EncodeToString(sum[:])[:16], nil
}

type signature struct {
	prehashed      bool
	id             [8]byte
	sig, global    []byte
	trustedComment string
}

func decodeSignature(text string) (*signature, error) {
	bad := errors.New("签名文件格式非法：Invalid encoding in minisign data")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) < 4 {
		return nil, bad
	}
	b, err1 := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	global, err2 := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[3]))
	comment, ok := strings.CutPrefix(lines[2], "trusted comment: ")
	if err1 != nil || err2 != nil || !ok || len(b) != 74 || len(global) != 64 || b[0] != 'E' || (b[1] != 'd' && b[1] != 'D') {
		return nil, bad
	}
	s := &signature{prehashed: b[1] == 'D', sig: b[10:], global: global, trustedComment: comment}
	copy(s.id[:], b[2:10])
	return s, nil
}

// verify accepts both the prehashed and the legacy form.
func (k PublicKey) verify(data []byte, s *signature) bool {
	if s.id != k.id {
		return false
	}
	if s.prehashed {
		sum := blake2b.Sum512(data)
		data = sum[:]
	}
	return ed25519.Verify(k.key, data, s.sig) &&
		ed25519.Verify(k.key, append(append([]byte{}, s.sig...), s.trustedComment...), s.global)
}

var errBadSignature = errors.New("包签名验签失败：签名无效或包内容被篡改")

func verifySignature(data []byte, sigText string, k PublicKey) error {
	s, err := decodeSignature(sigText)
	if err != nil {
		return err
	}
	if !k.verify(data, s) {
		return errBadSignature
	}
	return nil
}

// VerifyComment reports whether data carries sigText's signature, with its trusted comment (kernel self-update).
func (k PublicKey) VerifyComment(data []byte, sigText string) (comment string, ok bool, err error) {
	s, err := decodeSignature(sigText)
	if err != nil {
		return "", false, err
	}
	return s.trustedComment, k.verify(data, s), nil
}

type trustedKey struct {
	fingerprint string
	key         PublicKey
}

type sigOutcome struct {
	official, trusted bool
	authorFP, state   string
}

// classify tells who signed data; sigText nil means unsigned.
func classify(data []byte, sigText *string, official PublicKey, trusted []trustedKey) (sigOutcome, error) {
	if sigText == nil {
		return sigOutcome{state: "unsigned"}, nil
	}
	s, err := decodeSignature(*sigText)
	if err != nil {
		return sigOutcome{}, err
	}
	if official.verify(data, s) {
		return sigOutcome{official: true, state: "official"}, nil
	}
	for _, t := range trusted {
		if t.key.verify(data, s) {
			return sigOutcome{trusted: true, authorFP: t.fingerprint, state: "trusted"}, nil
		}
	}
	return sigOutcome{state: "untrusted"}, nil
}
