package db

import "encoding/hex"

// MasterKeyHex is the database key as the sqlcipher tool takes it (db_master_key_reveal).
func (d *DB) MasterKeyHex() string { return hex.EncodeToString(d.key) }
