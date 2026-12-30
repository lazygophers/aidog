// Package autostart is start-at-login registered under the names the Tauri app used
// (tauri-plugin-autostart / auto-launch: "AiDog"), so an upgraded user never starts twice.
// MyGo's SetOpenAtLogin would add a second entry: a login item on macOS, "com.aidog.desktop" on Windows.
package autostart

// Name is the Tauri product name.
const Name = "AiDog"
