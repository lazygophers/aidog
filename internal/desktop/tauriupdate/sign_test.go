package tauriupdate

import (
	"crypto"
	"encoding/base64"
	"io"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

// stub records what it is asked to sign and answers with fixed bytes: no key is ever made here.
type stub struct{ got *[][]byte }

func (stub) Public() crypto.PublicKey { return nil }
func (s stub) Sign(_ io.Reader, msg []byte, _ crypto.SignerOpts) ([]byte, error) {
	*s.got = append(*s.got, append([]byte(nil), msg...))
	return []byte(strings.Repeat("s", 64)), nil
}

func TestSignLayout(t *testing.T) {
	var got [][]byte
	out, err := Sign([]byte("payload"), [8]byte{1, 2, 3, 4, 5, 6, 7, 8}, stub{&got}, "timestamp:1\tfile:a.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	text, err := base64.StdEncoding.DecodeString(out)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(text), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "untrusted comment: ") || lines[2] != "trusted comment: timestamp:1\tfile:a.tar.gz" {
		t.Fatalf("%q", text)
	}
	sig, _ := base64.StdEncoding.DecodeString(lines[1])
	if len(sig) != 74 || string(sig[:2]) != "ED" || sig[2] != 1 || sig[9] != 8 {
		t.Fatalf("%x", sig)
	}
	sum := blake2b.Sum512([]byte("payload"))
	if len(got) != 2 || string(got[0]) != string(sum[:]) || string(got[1]) != strings.Repeat("s", 64)+"timestamp:1\tfile:a.tar.gz" {
		t.Fatalf("signed %q", got)
	}
}
