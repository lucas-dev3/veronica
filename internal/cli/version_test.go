package cli

import (
	"context"
	"runtime/debug"
	"strings"
	"testing"
)

func TestBuildVersion_ModuleVersionThenRevision(t *testing.T) {
	info := func(ver string, settings ...debug.BuildSetting) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: ver}, Settings: settings}, true
		}
	}
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "5b96b10c0ffee1234567890abcdef"}
	for _, c := range []struct {
		name string
		read func() (*debug.BuildInfo, bool)
		want string
	}{
		{"module version", info("v1.2.3", rev), "v1.2.3"},
		{"devel with revision", info("(devel)", rev), "5b96b10"},
		{"empty with revision", info("", rev), "5b96b10"},
		{"short revision", info("(devel)", debug.BuildSetting{Key: "vcs.revision", Value: "abc"}), "abc"},
		{"devel without revision", info("(devel)"), ""},
		{"other settings only", info("", debug.BuildSetting{Key: "vcs.time", Value: "x"}), ""},
		{"no build info", func() (*debug.BuildInfo, bool) { return nil, false }, ""},
		// Go 1.24+ stamps a pseudo-version in a git checkout: the short hash.
		{"pseudo-version", info("v0.0.0-20261129123456-11afe56abcde", rev), "11afe56"},
		{"pseudo-version dirty", info("v0.0.0-20261129123456-11afe56abcde+dirty", rev), "11afe56-dirty"},
		{"pseudo-version after a tag", info("v1.2.4-0.20261129123456-11afe56abcde"), "11afe56"},
		{"pseudo-version after a pre-release", info("v1.2.4-rc.1.0.20261129123456-11afe56abcde+dirty"), "11afe56-dirty"},
		{"tagged pre-release", info("v1.2.3-rc.1"), "v1.2.3-rc.1"},
		{"long tagged version cut to 16 cells", info("v1.2.3-rc.1+build.20261129"), "v1.2.3-rc.1+bui…"},
		{"empty without revision", info(""), ""},
	} {
		got := buildVersion(c.read)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if n := len([]rune(got)); n > 16 {
			t.Errorf("%s: %d cells", c.name, n)
		}
	}
}

func TestTuiOptions_VersionFromBuildInfo(t *testing.T) {
	old := readBuildInfo
	t.Cleanup(func() { readBuildInfo = old })
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "v9.8.7"}}, true
	}
	if got := tuiOptions(Deps{Getenv: func(string) string { return "" }}).Version; got != "v9.8.7" {
		t.Errorf("Version = %q", got)
	}
	readBuildInfo = func() (*debug.BuildInfo, bool) { return nil, false }
	if got := tuiOptions(Deps{Getenv: func(string) string { return "" }}).Version; got != "" {
		t.Errorf("Version without build info = %q", got)
	}
}

// --version prints and leaves: it needs no configuration, so it also works
// on a freshly downloaded binary.
func TestExecute_Version(t *testing.T) {
	old := readBuildInfo
	t.Cleanup(func() { readBuildInfo = old })
	for want, info := range map[string]*debug.BuildInfo{
		"veronica v9.8.7\n":                {Main: debug.Module{Version: "v9.8.7"}},
		"veronica (versão desconhecida)\n": nil,
	} {
		readBuildInfo = func() (*debug.BuildInfo, bool) { return info, info != nil }
		for _, arg := range []string{"--version", "-v", "version"} {
			var out, errOut strings.Builder
			code := Execute(context.Background(), []string{arg}, Deps{Out: &out, Err: &errOut})
			if code != 0 || out.String() != want || errOut.Len() != 0 {
				t.Errorf("%s: code %d out %q err %q, want %q", arg, code, out.String(), errOut.String(), want)
			}
		}
	}
}
