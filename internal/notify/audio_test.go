package notify

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPlayerCommandsFollowThePlatform(t *testing.T) {
	for _, c := range []struct {
		goos, kind, text, argv, env string
	}{
		{"darwin", "speech", "hi there", "say|hi there", ""},
		{"darwin", "speech", "", "say|(empty)", ""},
		{"darwin", "sound", "title", "afplay|/System/Library/Sounds/Pop.aiff", ""},
		{"windows", "sound", "", "powershell|-NoProfile|-Command|[console]::Beep(800, 200)", ""},
		{"windows", "speech", "hi", "powershell|-NoProfile|-NonInteractive|-Command|Add-Type -AssemblyName System.Speech; $s = New-Object System.Speech.Synthesis.SpeechSynthesizer; $s.Speak($env:AIDOG_SPEECH_TEXT)", "AIDOG_SPEECH_TEXT=hi"},
		{"linux", "speech", "hi", "spd-say|-w|hi", ""},
		{"plan9", "speech", "hi", "", ""},
	} {
		argv, env := player(c.goos, c.kind, c.text)
		if strings.Join(argv, "|") != c.argv || strings.Join(env, "|") != c.env {
			t.Error(c.goos, c.kind, argv, env)
		}
	}
}

// fakePlayer replaces the process runner: nothing is ever started.
func fakePlayer(t *testing.T, err error) (calls func() []string) {
	var mu sync.Mutex
	var seen []string
	old := runPlayer
	runPlayer = func(argv, env []string, timeout time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, strings.Join(argv, " ")+" "+timeout.String())
		return err
	}
	t.Cleanup(func() { runPlayer = old; audioSuspended.Store(false) })
	return func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(seen) }
}

func TestPlayAndBeepUseTheRunner(t *testing.T) {
	calls := fakePlayer(t, nil)
	// A Linux machine without the sound theme has no bell file; any existing file will do here.
	bell := linuxBell
	linuxBell = "audio_test.go"
	t.Cleanup(func() { linuxBell = bell })
	speech, _ := player(runtimeGOOS, "speech", "x")
	sound, _ := player(runtimeGOOS, "sound", "")
	if err := Play("speech", "x"); err != nil {
		t.Fatal(err)
	}
	if err := Play("sound", ""); err != nil {
		t.Fatal(err)
	}
	Beep()
	for end := time.Now().Add(2 * time.Second); len(calls()) < 3 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	want := []string{strings.Join(speech, " ") + " 5m0s", strings.Join(sound, " ") + " 15s", strings.Join(sound, " ") + " 0s"}
	if !slices.Equal(calls(), want) {
		t.Fatal(calls(), want)
	}
}

// The real runner, driven with commands that make no sound.
func TestRunProcessReportsTheEnd(t *testing.T) {
	if err := runProcess([]string{"true"}, nil, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := runProcess([]string{"false"}, nil, 0); err == nil || err.Error() != "audio player exited: exit status: 1" {
		t.Fatal(err)
	}
	if err := runProcess([]string{"sleep", "5"}, nil, 50*time.Millisecond); err == nil || err.Error() != "audio timed out" {
		t.Fatal(err)
	}
	if err := runProcess([]string{"aidog-no-such-player"}, nil, time.Second); err == nil || !strings.HasPrefix(err.Error(), "spawn audio player: ") {
		t.Fatal(err)
	}
}

func TestUnconfirmedStopSuspendsAudio(t *testing.T) {
	calls := fakePlayer(t, errStopUnconfirmed)
	if err := Play("speech", "a"); !errors.Is(err, errStopUnconfirmed) {
		t.Fatal(err)
	}
	if err := Play("speech", "b"); err == nil || err.Error() != "audio suspended: previous audio stop not confirmed" || len(calls()) != 1 {
		t.Fatal(err, calls())
	}
}
