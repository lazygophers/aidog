module github.com/lazygophers/aidog

go 1.27

require (
	github.com/andybalholm/brotli v1.3.0
	github.com/danieljoos/wincred v1.2.3
	github.com/klauspost/compress v1.21.0
	github.com/mattn/go-sqlite3 v1.14.55
	github.com/zalando/go-keyring v0.2.9
	golang.org/x/sys v0.27.0
)

require github.com/godbus/dbus/v5 v5.2.2 // indirect

replace github.com/mattn/go-sqlite3 => ./third_party/go-sqlite3
