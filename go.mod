module github.com/lazygophers/aidog

go 1.27.3

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/andybalholm/brotli v1.3.0
	github.com/coder/websocket v1.8.16
	github.com/danieljoos/wincred v1.2.3
	github.com/dlclark/regexp2 v1.12.0
	github.com/dop251/goja v0.0.0-20261220122146-9812e7653544
	github.com/egoist/mygo v1.0.0-beta.14
	github.com/fsnotify/fsnotify v1.10.1
	github.com/google/uuid v1.3.0
	github.com/klauspost/compress v1.21.0
	github.com/mattn/go-sqlite3 v1.14.55
	github.com/pkoukk/tiktoken-go v0.1.8
	github.com/pkoukk/tiktoken-go-loader v0.0.2
	github.com/tetratelabs/wazero v1.12.0
	github.com/zalando/go-keyring v0.2.9
	golang.org/x/crypto v0.61.0
	golang.org/x/sys v0.51.0
	golang.org/x/text v0.45.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/dlclark/regexp2/v2 v2.11.0 // indirect
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/net v0.64.0 // indirect
)

replace github.com/mattn/go-sqlite3 => ./third_party/go-sqlite3
