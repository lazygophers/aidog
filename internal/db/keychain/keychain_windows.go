// Package keychain reads the master key entry that old Rust builds stored in the system keychain.
package keychain

import (
	"encoding/binary"
	"errors"
	"unicode/utf16"

	"github.com/danieljoos/wincred"
)

// Get returns the base64 key; found is false when there is no entry.
// The Rust keyring crate names the credential "<user>.<service>" and stores UTF-16LE.
// Not verified on a real Windows machine.
func Get() (secret string, found bool, err error) {
	c, err := wincred.GetGenericCredential("db-master-key.aidog")
	if errors.Is(err, wincred.ErrElementNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	u := make([]uint16, len(c.CredentialBlob)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(c.CredentialBlob[2*i:])
	}
	return string(utf16.Decode(u)), true, nil
}
