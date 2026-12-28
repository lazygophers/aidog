//go:build !windows

// Package keychain reads the master key entry that 0.1.22 and earlier stored in the system keychain.
package keychain

import (
	"errors"

	"github.com/zalando/go-keyring"
)

// Get returns the base64 key; found is false when there is no entry.
func Get() (secret string, found bool, err error) {
	s, err := keyring.Get("aidog", "db-master-key")
	if errors.Is(err, keyring.ErrNotFound) {
		return "", false, nil
	}
	return s, err == nil, err
}
