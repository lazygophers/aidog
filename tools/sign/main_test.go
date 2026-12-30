package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/scrypt"

	"github.com/lazygophers/aidog/internal/kernel"
	"github.com/lazygophers/aidog/internal/plugin"
)

// testKey is a throwaway key pair in the file formats of `tauri signer generate`.
func testKey(t *testing.T, kdf, password string) (secret, public string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	id := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	chk := blake2b.Sum256(bytes.Join([][]byte{[]byte("Ed"), id, priv}, nil))
	body := bytes.Join([][]byte{id, priv, chk[:]}, nil)
	salt := bytes.Repeat([]byte{7}, 32)
	// The smallest libsodium limits (N=2^10, r=8, p=1), so that the test is quick.
	if kdf == "Sc" {
		mask, err := scrypt.Key([]byte(password), salt, 1<<10, 8, 1, len(body))
		if err != nil {
			t.Fatal(err)
		}
		for i := range body {
			body[i] ^= mask[i]
		}
	}
	bin := bytes.Join([][]byte{[]byte("Ed" + kdf + "B2"), salt,
		binary.LittleEndian.AppendUint64(nil, 32768), binary.LittleEndian.AppendUint64(nil, 16<<20), body}, nil)
	b64 := base64.StdEncoding.EncodeToString
	wrap := func(comment string, b []byte) string {
		return b64([]byte("untrusted comment: " + comment + "\n" + b64(b) + "\n"))
	}
	return wrap("rsign encrypted secret key", bin), wrap("minisign public key", bytes.Join([][]byte{[]byte("Ed"), id, pub}, nil))
}

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The kernel and desktop updaters accept what the tool writes, and only for the signed bytes.
func TestSignatureIsAcceptedByTheUpdaters(t *testing.T) {
	for _, c := range []struct{ kdf, password string }{{"Sc", ""}, {"Sc", "secret"}, {"\x00\x00", ""}} {
		secret, public := testKey(t, c.kdf, c.password)
		t.Setenv("TAURI_SIGNING_PRIVATE_KEY", secret)
		t.Setenv("TAURI_SIGNING_PRIVATE_KEY_PASSWORD", c.password)
		t.Setenv("AIDOG_UPDATE_PUBKEY_B64", public)
		file := write(t, t.TempDir(), "AiDog.app.tar.gz", "payload")
		if err := run([]string{"-app-version", "1.2.3", file}, io.Discard); err != nil {
			t.Fatalf("%q: %v", c.kdf, err)
		}
		sig, err := os.ReadFile(file + ".sig")
		if err != nil {
			t.Fatal(err)
		}
		if err := kernel.VerifyPackage([]byte("payload"), string(sig), "1.2.3"); err != nil {
			t.Errorf("%q: %v", c.kdf, err)
		}
		if err := kernel.VerifyPackage([]byte("tampered"), string(sig), "1.2.3"); err == nil {
			t.Errorf("%q: tampered package accepted", c.kdf)
		}
		text, _ := base64.StdEncoding.DecodeString(string(sig))
		lines := strings.Split(string(text), "\n")
		if len(lines) != 5 || lines[0] != "untrusted comment: signature from tauri secret key" ||
			!strings.HasPrefix(lines[2], "trusted comment: timestamp:") ||
			!strings.HasSuffix(lines[2], "\tfile:AiDog.app.tar.gz\tversion:1.2.3") {
			t.Errorf("%q: %q", c.kdf, text)
		}
	}
}

func TestWrongPassword(t *testing.T) {
	secret, _ := testKey(t, "Sc", "secret")
	file := write(t, t.TempDir(), "f", "x")
	key := write(t, t.TempDir(), "k", secret)
	err := run([]string{"-f", key, "-p", "wrong", file}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "password") {
		t.Errorf("got %v", err)
	}
}

// -raw writes a plugin package.sig: accepted by the Node verifier of plugins/README.md.
func TestRawSignatureForPluginPackages(t *testing.T) {
	secret, public := testKey(t, "Sc", "")
	dir := t.TempDir()
	file := write(t, dir, "package.json", "{}\n")
	sig := filepath.Join(dir, "package.sig")
	if err := run([]string{"-f", write(t, dir, "k", secret), "-raw", "-o", sig, file}, io.Discard); err != nil {
		t.Fatal(err)
	}
	pub, err := plugin.PublicKeyFromB64(public)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(sig)
	if _, ok, err := pub.VerifyComment([]byte("{}\n"), string(text)); !ok || err != nil {
		t.Errorf("plugin verify: %v %v", ok, err)
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	if out, err := exec.Command("node", "../../scripts/verify-plugin-signature.mjs", file, sig, public).CombinedOutput(); err != nil {
		t.Errorf("node verify: %v: %s", err, out)
	}
}

// A signature made by the real `tauri signer` with the official key has the same layout and parses.
func TestOfficialSignatureStillVerifies(t *testing.T) {
	data, err1 := os.ReadFile("../../plugins/zhipu/package.json")
	sig, err2 := os.ReadFile("../../plugins/zhipu/package.sig")
	pub, err3 := plugin.OfficialPublicKey()
	if err1 != nil || err2 != nil || err3 != nil {
		t.Fatal(err1, err2, err3)
	}
	comment, ok, err := pub.VerifyComment(data, string(sig))
	if !ok || err != nil || !strings.HasPrefix(comment, "timestamp:") {
		t.Errorf("%v %v %q", ok, err, comment)
	}
	if !strings.HasPrefix(string(sig), "untrusted comment: signature from tauri secret key\n") {
		t.Errorf("untrusted comment: %q", sig)
	}
}
