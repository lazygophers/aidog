// Command latestjson writes the updater manifest of a release from its asset directory, in the form
// tauri-action published for the Tauri app (old apps update from it) plus the kernel entries.
//
//	latestjson -dir dist -version 1.2.3 -repo owner/name -notes packaging/release-notes.md [-partial]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// assets maps each release file to its platform keys; %s is the version.
var assets = []struct {
	file string
	keys []string
}{
	{"AiDog_aarch64.app.tar.gz", []string{"darwin-aarch64", "darwin-aarch64-app"}},
	{"AiDog_x64.app.tar.gz", []string{"darwin-x86_64", "darwin-x86_64-app"}},
	// The plain windows key is the NSIS installer (Tauri put the MSI there); MSI installs ask for -msi.
	{"AiDog_%s_x64-setup.exe", []string{"windows-x86_64", "windows-x86_64-nsis"}},
	{"AiDog_%s_x64_en-US.msi", []string{"windows-x86_64-msi"}},
	{"aidog-kernel-aarch64-apple-darwin", []string{"macos-aarch64-kernel"}},
	{"aidog-kernel-x86_64-apple-darwin", []string{"macos-x86_64-kernel"}},
	{"aidog-kernel-x86_64-unknown-linux-gnu", []string{"linux-x86_64-kernel"}},
	{"aidog-kernel-x86_64-pc-windows-msvc.exe", []string{"windows-x86_64-kernel"}},
}

type entry struct {
	Signature string `json:"signature"`
	URL       string `json:"url"`
}

// manifest requires every asset and its .sig, unless partial (a local build of one platform).
func manifest(dir, version, repo, notes string, now time.Time, partial bool) ([]byte, error) {
	platforms := map[string]entry{}
	for _, a := range assets {
		name := strings.Replace(a.file, "%s", version, 1)
		_, err := os.Stat(filepath.Join(dir, name))
		var sig []byte
		if err == nil {
			sig, err = os.ReadFile(filepath.Join(dir, name+".sig"))
		}
		if err != nil {
			if partial && os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, key := range a.keys {
			platforms[key] = entry{strings.TrimSpace(string(sig)),
				fmt.Sprintf("https://github.com/%s/releases/download/v%s/%s", repo, version, name)}
		}
	}
	if len(platforms) == 0 {
		return nil, fmt.Errorf("no release asset in %s", dir)
	}
	return json.MarshalIndent(struct {
		Version   string           `json:"version"`
		Notes     string           `json:"notes"`
		PubDate   string           `json:"pub_date"`
		Platforms map[string]entry `json:"platforms"`
	}{version, notes, now.UTC().Format("2006-01-02T15:04:05.000Z"), platforms}, "", "  ")
}

func main() {
	dir := flag.String("dir", "", "directory holding the release assets; latest.json is written there")
	version := flag.String("version", "", "release version, without v")
	repo := flag.String("repo", "", "GitHub owner/name")
	notesFile := flag.String("notes", "", "release notes file")
	partial := flag.Bool("partial", false, "allow missing platforms")
	flag.Parse()
	err := func() error {
		if *dir == "" || *version == "" || *repo == "" {
			return fmt.Errorf("-dir, -version and -repo are required")
		}
		var notes []byte
		if *notesFile != "" {
			var err error
			if notes, err = os.ReadFile(*notesFile); err != nil {
				return err
			}
		}
		text, err := manifest(*dir, *version, *repo, strings.TrimRight(string(notes), "\n"), time.Now(), *partial)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(*dir, "latest.json"), append(text, '\n'), 0o644)
	}()
	if err != nil {
		fmt.Fprintln(os.Stderr, "latestjson:", err)
		os.Exit(1)
	}
}
