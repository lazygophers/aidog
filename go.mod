module github.com/lazygophers/aidog

go 1.27

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/andybalholm/brotli v1.3.0
	github.com/coder/websocket v1.8.16
	github.com/danieljoos/wincred v1.2.3
	github.com/dlclark/regexp2 v1.12.0
	github.com/klauspost/compress v1.21.0
	github.com/mattn/go-sqlite3 v1.14.55
	github.com/pkoukk/tiktoken-go v0.1.8
	github.com/pkoukk/tiktoken-go-loader v0.0.2
	github.com/zalando/go-keyring v0.2.9
	golang.org/x/sys v0.51.0
	golang.org/x/text v0.45.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/google/uuid v1.3.0 // indirect
)

replace github.com/mattn/go-sqlite3 => ./third_party/go-sqlite3
