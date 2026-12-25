// Package importexport is the .aidogx export / import and the cc-switch and sub2api imports
// (Rust gateway/import_export).
package importexport

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"syscall"

	"github.com/lazygophers/aidog/internal/backup"
)

const (
	scopePlatform      = "platform"
	scopeGroup         = "group"
	scopeGroupPlatform = "group_platform"
	scopeSetting       = "setting"
	scopeCodex         = "codex"
	scopeClaudeCode    = "claude_code"
	scopeSkills        = "skills"
	scopeMCP           = "mcp"
	scopeMiddleware    = "middleware"
	scopeModelPrice    = "model_price"
)

// internalSetting marks rows a backup neither carries nor restores.
func internalSetting(scope, key string) bool {
	return scope == "global" && (key == "workbench_enabled" || strings.HasPrefix(key, "workbench_enabled_")) ||
		scope == "plugin" && key == "auto_update_default_on"
}

// Manifest is the container metadata.
type Manifest struct {
	FormatVersion uint32   `json:"format_version" serde:"req"`
	AidogVersion  string   `json:"aidog_version" serde:"req"`
	CreatedAt     string   `json:"created_at" serde:"req"`
	SourceMachine string   `json:"source_machine" serde:"req"`
	Scopes        []string `json:"scopes" serde:"req"`
	Checksum      string   `json:"checksum" serde:"req"`
}

type namedText struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type agentState struct {
	Display string `json:"display"`
	Enabled bool   `json:"enabled"`
}

type skillScope struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
}

type skillEntry struct {
	Name   string       `json:"name"`
	Source string       `json:"source"`
	Scope  skillScope   `json:"scope"`
	Agents []agentState `json:"agents"`
}

// payload is the plaintext document; field order is the order Rust re-serializes.
type payload struct {
	Manifest                Manifest          `json:"manifest"`
	Platform                []json.RawMessage `json:"platform"`
	Group                   []json.RawMessage `json:"group"`
	GroupPlatform           [][2]string       `json:"group_platform"`
	Setting                 [][3]string       `json:"setting"`
	CodexGlobal             *string           `json:"codex_global"`
	CodexProfiles           []namedText       `json:"codex_profiles"`
	ClaudeCodeGlobal        *string           `json:"claude_code_global"`
	ClaudeCodeGroupSettings []namedText       `json:"claude_code_group_settings"`
	Skills                  []skillEntry      `json:"skills"`
	MCP                     []json.RawMessage `json:"mcp"`
	Middleware              []json.RawMessage `json:"middleware"`
	ModelPrice              []json.RawMessage `json:"model_price"`
}

// defaults makes every list serialize as [] rather than null.
func (p *payload) defaults() {
	list := func(l *[]json.RawMessage) {
		if *l == nil {
			*l = []json.RawMessage{}
		}
	}
	list(&p.Platform)
	list(&p.Group)
	list(&p.MCP)
	list(&p.Middleware)
	list(&p.ModelPrice)
	if p.Manifest.Scopes == nil {
		p.Manifest.Scopes = []string{}
	}
	if p.GroupPlatform == nil {
		p.GroupPlatform = [][2]string{}
	}
	if p.Setting == nil {
		p.Setting = [][3]string{}
	}
	if p.CodexProfiles == nil {
		p.CodexProfiles = []namedText{}
	}
	if p.ClaudeCodeGroupSettings == nil {
		p.ClaudeCodeGroupSettings = []namedText{}
	}
	if p.Skills == nil {
		p.Skills = []skillEntry{}
	}
}

// serialize is the serde_json form of the document.
func (p *payload) serialize() ([]byte, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return backup.Canonical(b)
}

// sealed fills the checksum (SHA-256 of the document with the field empty) and serializes.
func (p *payload) sealed() ([]byte, error) {
	p.defaults()
	p.Manifest.Checksum = ""
	b, err := p.serialize()
	if err != nil {
		return nil, fmt.Errorf("serialize payload: %w", err)
	}
	p.Manifest.Checksum = sum(b)
	return p.serialize()
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// parsePayload reads a plaintext document and checks its checksum.
func parsePayload(plain []byte) (*payload, error) {
	var p payload
	var head struct {
		Manifest map[string]json.RawMessage `json:"manifest"`
	}
	if err := json.Unmarshal(plain, &p); err != nil {
		return nil, fmt.Errorf("parse payload: %w", err)
	}
	if err := json.Unmarshal(plain, &head); err != nil || head.Manifest == nil {
		return nil, errors.New("parse payload: missing field `manifest`")
	}
	for _, k := range []string{"format_version", "aidog_version", "created_at", "source_machine", "scopes", "checksum"} {
		if _, ok := head.Manifest[k]; !ok {
			return nil, fmt.Errorf("parse payload: missing field `%s`", k)
		}
	}
	p.defaults()
	stored := p.Manifest.Checksum
	p.Manifest.Checksum = ""
	b, err := p.serialize()
	if err != nil {
		return nil, fmt.Errorf("reserialize for checksum: %w", err)
	}
	if calc := sum(b); calc != stored {
		return nil, fmt.Errorf("checksum mismatch: stored %s != calculated %s", stored, calc)
	}
	p.Manifest.Checksum = stored
	return &p, nil
}

// checkFileNames refuses profile / group names that would leave their config directory once
// joined into a file path (Rust does not check; a crafted file could write anywhere).
func checkFileNames(p *payload) error {
	check := func(kind string, list []namedText) error {
		for _, t := range list {
			if t.Name == "" || t.Name == "." || strings.Contains(t.Name, "..") || strings.ContainsAny(t.Name, "/\\\x00") {
				return fmt.Errorf("invalid %s name %q: path separators and .. are not allowed", kind, t.Name)
			}
		}
		return nil
	}
	if err := check("codex profile", p.CodexProfiles); err != nil {
		return err
	}
	return check("claude code group", p.ClaudeCodeGroupSettings)
}

const (
	nonceLen = 12
	keyLen   = 32
	headLen  = 60
)

var (
	pad     = sha256.Sum256([]byte("ADGX\x01aidog-salt-v1"))
	hmacKey = sha256.Sum256(append(pad[:], "hmac-v1"...))
)

// decrypt opens an .aidogx container (the writer is backup.Encrypt).
func decrypt(file []byte) ([]byte, error) {
	if len(file) < headLen+sha256.Size {
		return nil, fmt.Errorf("file too short: %d bytes (need >= %d)", len(file), headLen+sha256.Size)
	}
	if string(file[:4]) != "ADGX" {
		return nil, errors.New("bad magic: not an .aidogx file")
	}
	if file[4] != 1 {
		return nil, fmt.Errorf("unsupported version: %d", file[4])
	}
	if file[5] != 0 {
		return nil, fmt.Errorf("unknown flags: %d", file[5])
	}
	if file[6] != nonceLen || file[7] != keyLen {
		return nil, fmt.Errorf("bad lengths: nonce=%d key=%d", file[6], file[7])
	}
	end := len(file) - sha256.Size
	mac := hmac.New(sha256.New, hmacKey[:])
	mac.Write(file[:end])
	if !hmac.Equal(mac.Sum(nil), file[end:]) {
		return nil, errors.New("hmac verification failed: file corrupted or tampered")
	}
	declared := binary.LittleEndian.Uint64(file[52:headLen])
	if declared != uint64(end-headLen) {
		return nil, fmt.Errorf("payload length mismatch: declared %d, actual %d", declared, end-headLen)
	}
	key := make([]byte, keyLen)
	for i := range key {
		key[i] = file[8+i] ^ pad[i]
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := g.Open(nil, file[40:52], file[headLen:end], nil)
	if err != nil {
		return nil, errors.New("aes-gcm decrypt failed: wrong key or corrupted ciphertext")
	}
	return bytes.Clone(plain), nil
}

// ioErr words a file error as Rust's io::Error does.
func ioErr(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		s := errno.Error()
		return fmt.Errorf("%s%s (os error %d)", strings.ToUpper(s[:1]), s[1:], int(errno))
	}
	return err
}

// ImportItem is one selectable entry.
type ImportItem struct {
	Scope    string `json:"scope"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	Conflict bool   `json:"conflict"`
}

// ConflictItem is one entry that would overwrite something.
type ConflictItem struct {
	Scope    string `json:"scope"`
	Key      string `json:"key"`
	Existing string `json:"existing_summary"`
	Incoming string `json:"incoming_summary"`
}

// Preview is what import_read_file and export_preview return.
type Preview struct {
	Manifest  Manifest       `json:"manifest"`
	Scopes    []string       `json:"scopes"`
	Conflicts []ConflictItem `json:"conflicts"`
	Counts    map[string]int `json:"counts"`
	Items     []ImportItem   `json:"items"`
}

// Decision is what to do with one conflicting entry: overwrite, skip or rename.
type Decision struct {
	Scope, Key, Kind, NewKey string
}

// Report is the outcome of an import.
type Report struct {
	Applied map[string]int `json:"applied"`
	Skipped map[string]int `json:"skipped"`
	Errors  []string       `json:"errors"`
}

// Selection is the (scope, key) whitelist; nil selects everything.
type Selection map[[2]string]bool

func (s Selection) has(scope, key string) bool { return s == nil || s[[2]string{scope, key}] }
