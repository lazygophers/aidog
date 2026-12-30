// Command sign writes the minisign signature of files with the Tauri updater key, in the format of
// `tauri signer sign` (<file>.sig, the base64 of the minisign text); it replaces that CLI.
//
//	sign [-f keyfile] [-p password] [-app-version V] file...   -> file.sig
//	sign [-f keyfile] -raw -o package.sig package.json         -> plain minisign text (plugin packages)
//
// Without -f the key comes from TAURI_SIGNING_PRIVATE_KEY (the key or its path), the password from
// TAURI_SIGNING_PRIVATE_KEY_PASSWORD.
package main

import (
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/lazygophers/aidog/internal/desktop/tauriupdate"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sign:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("sign", flag.ContinueOnError)
	keyFile := flags.String("f", "", "private key file (default: $TAURI_SIGNING_PRIVATE_KEY)")
	password := flags.String("p", os.Getenv("TAURI_SIGNING_PRIVATE_KEY_PASSWORD"), "private key password")
	version := flags.String("app-version", "", "version bound into the trusted comment")
	raw := flags.Bool("raw", false, "write the plain minisign text instead of its base64")
	out := flags.String("o", "", "output file, for a single input (default: <file>.sig)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() == 0 || *out != "" && flags.NArg() != 1 {
		return errors.New("usage: sign [-f keyfile] [-p password] [-app-version V] [-raw] [-o out] file...")
	}
	text := *keyFile
	if text == "" {
		if text = os.Getenv("TAURI_SIGNING_PRIVATE_KEY"); text == "" {
			return errors.New("no private key: pass -f or set TAURI_SIGNING_PRIVATE_KEY")
		}
	}
	if b, err := os.ReadFile(text); err == nil {
		text = string(b)
	} else if *keyFile != "" {
		return err
	}
	id, key, err := parseKey(text, *password)
	if err != nil {
		return err
	}
	for _, file := range flags.Args() {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		comment := fmt.Sprintf("timestamp:%d\tfile:%s", time.Now().Unix(), filepath.Base(file))
		if *version != "" {
			comment += "\tversion:" + *version
		}
		sig, err := tauriupdate.Sign(data, id, key, comment)
		if err != nil {
			return err
		}
		if *raw {
			plain, err := base64.StdEncoding.DecodeString(sig)
			if err != nil {
				return err
			}
			sig = string(plain)
		}
		target := *out
		if target == "" {
			target = file + ".sig"
		}
		if err := os.WriteFile(target, []byte(sig), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(stdout, target)
	}
	return nil
}
