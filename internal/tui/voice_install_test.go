package tui

import (
	"strings"
	"testing"
)

func TestVoiceInstallPerSystem(t *testing.T) {
	mac := strings.Join(voiceInstallFor("darwin"), "\n")
	if mac != "brew install sox whisper-cpp" {
		t.Errorf("mac: %q", mac)
	}
	if linux := strings.Join(voiceInstallFor("linux"), "\n"); !strings.Contains(linux, "apt install") || !strings.Contains(linux, "whisper-cli") {
		t.Errorf("linux: %q", linux)
	}
}
