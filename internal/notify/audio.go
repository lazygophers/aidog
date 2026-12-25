package notify

// System sound and speech, as Rust aidog_notification/src/{audio,tts}.rs: the player process
// ending is the end of the playback.

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
)

const (
	runtimeGOOS = runtime.GOOS
	popSound    = "/System/Library/Sounds/Pop.aiff"
	linuxBell   = "/usr/share/sounds/freedesktop/stereo/bell.oga"
)

var (
	audioSuspended     atomic.Bool
	errStopUnconfirmed = errors.New("audio exceeded hard deadline, stop not confirmed")
)

// runPlayer starts a player and waits for it; tests replace it. No test binary ever makes a
// sound, as the Rust executor under cfg(test).
var runPlayer = func(argv, env []string, timeout time.Duration) error {
	if testing.Testing() {
		return nil
	}
	return runProcess(argv, env, timeout)
}

// player is the command of a "sound" or "speech" on goos; nil when there is none.
func player(goos, kind, text string) (argv, env []string) {
	speech := kind == "speech"
	if speech && text == "" {
		text = "(empty)"
	}
	switch {
	case goos == "darwin" && speech:
		return []string{"say", text}, nil
	case goos == "darwin":
		return []string{"afplay", popSound}, nil
	case goos == "windows" && speech:
		return []string{"powershell", "-NoProfile", "-NonInteractive", "-Command",
			"Add-Type -AssemblyName System.Speech; $s = New-Object System.Speech.Synthesis.SpeechSynthesizer; $s.Speak($env:AIDOG_SPEECH_TEXT)"}, []string{"AIDOG_SPEECH_TEXT=" + text}
	case goos == "windows":
		return []string{"powershell", "-NoProfile", "-Command", "[console]::Beep(800, 200)"}, nil
	case goos == "linux" && speech:
		return []string{"spd-say", "-w", text}, nil
	case goos == "linux":
		if _, err := os.Stat(linuxBell); err == nil {
			return []string{"paplay", linuxBell}, nil
		}
	}
	return nil, nil
}

// runProcess waits for the player; a timeout of 0 waits without limit. A player that outlives
// the timeout is killed.
func runProcess(argv, env []string, timeout time.Duration) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("spawn audio player: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var expired <-chan time.Time
	if timeout > 0 {
		expired = time.After(timeout)
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit) && exit.Exited():
			return fmt.Errorf("audio player exited: exit status: %d", exit.ExitCode())
		case err != nil:
			return fmt.Errorf("audio player exited: %w", err)
		}
		return nil
	case <-expired:
		_ = cmd.Process.Kill()
		select {
		case <-done:
			return errors.New("audio timed out")
		case <-time.After(time.Second):
			return errStopUnconfirmed
		}
	}
}

// Play plays a "sound" or "speech" and returns when it ended. Once a player could not be
// stopped, no new audio starts until the process restarts.
func Play(kind, text string) error {
	if audioSuspended.Load() {
		return errors.New("audio suspended: previous audio stop not confirmed")
	}
	argv, env := player(runtime.GOOS, kind, text)
	if argv == nil {
		return errors.New("no audio command available for this platform")
	}
	timeout := 300 * time.Second
	if kind == "sound" {
		timeout = 15 * time.Second
	}
	err := runPlayer(argv, env, timeout)
	if errors.Is(err, errStopUnconfirmed) {
		audioSuspended.Store(true)
		slog.Warn("notify: audio player stop not confirmed, suspending new audio until restart")
	}
	return err
}

// Beep starts the system beep and returns at once (tts.rs play_beep); a failure is only logged.
func Beep() {
	argv, env := player(runtime.GOOS, "sound", "")
	run := runPlayer
	go func() {
		defer applog.Keep()
		if argv == nil {
			if runtime.GOOS == "linux" {
				fmt.Print("\a") // terminal bell
			}
			return
		}
		warn("notify: beep failed", run(argv, env, 0))
	}()
}
