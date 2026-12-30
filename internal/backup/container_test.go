package backup

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

// decrypt opens a container the way the frozen version does; only tests need it until the
// import commands are ported.
func decrypt(file []byte) ([]byte, error) {
	if len(file) < 92 || string(file[:8]) != header {
		return nil, errors.New("bad header")
	}
	body := len(file) - 32
	mac := hmac.New(sha256.New, hmacKey[:])
	mac.Write(file[:body])
	if !hmac.Equal(mac.Sum(nil), file[body:]) || binary.LittleEndian.Uint64(file[52:60]) != uint64(body-60) {
		return nil, errors.New("corrupted")
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = file[8+i] ^ pad[i]
	}
	g, err := gcm(key)
	if err != nil {
		return nil, err
	}
	return g.Open(nil, file[40:52], file[60:body], nil)
}
