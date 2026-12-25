package desktop

// The administrator step of tauri-plugin-updater's macOS install, for an app this user cannot write.

import "strings"

const swapBundleJXA = `function run(argv) {
  ObjC.import("stdio");
  return $.renamex_np(argv[0], argv[1], 2) === 0 ? "swapped" : "failed";
}`

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// privilegedScript is the AppleScript that swaps staged in for target, or moves it where the file
// system cannot swap, deleting the old app only once the new one is in place.
func privilegedScript(target, staged, backup string) string {
	swap, t, s, b := shQuote(swapBundleJXA), shQuote(target), shQuote(staged), shQuote(backup)
	command := `case "$(/usr/bin/osascript -l JavaScript -e ` + swap + " " + s + " " + t + ` 2>/dev/null)" in swapped) rm -rf ` + s +
		`;; failed) mv -f ` + t + " " + b + " && { mv -f " + s + " " + t + " || { mv -f " + b + " " + t + "; exit 1; }; } && rm -rf " + b +
		`;; *) exit 1;; esac`
	quoted := strings.ReplaceAll(strings.ReplaceAll(command, `\`, `\\`), `"`, `\"`)
	return `do shell script "` + quoted + `" with administrator privileges`
}
