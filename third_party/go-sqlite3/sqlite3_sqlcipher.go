// Local addition (aidog): build flags for the bundled SQLCipher 4.20.0 amalgamation.
// Crypto backend matches the Rust build: CommonCrypto on macOS, OpenSSL on Linux.
// Windows uses OpenSSL from MSYS2 mingw64 (Rust vendors OpenSSL; libtomcrypt would need its sources compiled in this package).

package sqlite3

/*
#cgo CFLAGS: -DSQLITE_HAS_CODEC -DSQLITE_TEMP_STORE=2
#cgo CFLAGS: -DSQLITE_EXTRA_INIT=sqlcipher_extra_init -DSQLITE_EXTRA_SHUTDOWN=sqlcipher_extra_shutdown
#cgo darwin CFLAGS: -DSQLCIPHER_CRYPTO_CC
#cgo darwin LDFLAGS: -framework Security -framework CoreFoundation
#cgo linux CFLAGS: -DSQLCIPHER_CRYPTO_OPENSSL
#cgo linux LDFLAGS: -lcrypto
#cgo windows CFLAGS: -DSQLCIPHER_CRYPTO_OPENSSL -IC:/msys64/mingw64/include
#cgo windows LDFLAGS: -LC:/msys64/mingw64/lib -Wl,-Bstatic -lcrypto -Wl,-Bdynamic -lws2_32 -lbcrypt -lcrypt32 -luser32 -ladvapi32
*/
import "C"
