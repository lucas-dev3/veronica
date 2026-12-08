package update

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// install runs install.sh against a fake release and returns its output.
func install(t *testing.T, program, sum string) (dir, out string, err error) {
	t.Helper()
	return installIn(t, t.TempDir(), program, sum)
}

func installIn(t *testing.T, home, program, sum string, env ...string) (dir, out string, err error) {
	t.Helper()
	asset := "veronica_" + runtime.GOOS + "_" + runtime.GOARCH
	if sum == "" {
		sum = fmt.Sprintf("%x", sha256.Sum256([]byte(program)))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + asset:
			fmt.Fprint(w, program)
		case "/SHA256SUMS":
			fmt.Fprintf(w, "%s  veronica_other\n%s  %s\n", strings.Repeat("0", 64), sum, asset)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	dir = filepath.Join(home, ".local", "bin")
	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append([]string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "VERONICA_DOWNLOAD_BASE=" + srv.URL}, env...)
	b, err := cmd.CombinedOutput()
	return dir, string(b), err
}

const program = "#!/bin/sh\necho veronica v9.9.9\n"

func TestInstallScript(t *testing.T) {
	dir, out, err := install(t, program, "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	exe := filepath.Join(dir, "veronica")
	got, err := exec.Command(exe, "--version").Output()
	if err != nil || string(got) != "veronica v9.9.9\n" {
		t.Fatalf("installed program: %q %v", got, err)
	}
	// The folder is not in the PATH of this run: it says how to add it.
	if !strings.Contains(out, "veronica v9.9.9") || !strings.Contains(out, "PATH") {
		t.Errorf("output:\n%s", out)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".veronica-*")); len(left) != 0 {
		t.Errorf("leftovers %v", left)
	}
}

func TestInstallScript_RefusesAndLeavesNothing(t *testing.T) {
	for name, c := range map[string]struct{ program, sum, want string }{
		"checksum":     {program, strings.Repeat("a", 64), "SHA256"},
		"does not run": {"#!/bin/sh\nexit 1\n", "", "não abriu"},
	} {
		dir, out, err := install(t, c.program, c.sum)
		if err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: err %v\n%s", name, err, out)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, "*veronica*")); len(left) != 0 {
			t.Errorf("%s: left %v", name, left)
		}
	}
}

func TestInstallScript_NoRelease(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "VERONICA_DOWNLOAD_BASE=" + srv.URL}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "não foi possível baixar") {
		t.Errorf("err %v\n%s", err, out)
	}
}

// Reinstalling works over what an update left, even both names on one file.
func TestInstallScript_OverAnUpdate(t *testing.T) {
	dir, out, err := install(t, program, "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	exe := filepath.Join(dir, "veronica")
	if err := os.Link(exe, exe+".anterior"); err != nil {
		t.Fatal(err)
	}
	// The same script again, in the same home.
	home := filepath.Dir(filepath.Dir(dir))
	_, out, err = installIn(t, home, "#!/bin/sh\necho veronica v9.9.10\n", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	prev, err := exec.Command(exe+".anterior", "--version").Output()
	if err != nil || string(prev) != "veronica v9.9.9\n" {
		t.Errorf("previous %q %v", prev, err)
	}
}

// Running the installer again keeps the older version, not a copy of the new.
func TestInstallScript_AgainKeepsThePrevious(t *testing.T) {
	home := t.TempDir()
	const next = "#!/bin/sh\necho veronica v9.9.10\n"
	var dir string
	for _, p := range []string{program, next, next} {
		d, out, err := installIn(t, home, p, "")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		dir = d
	}
	prev, err := exec.Command(filepath.Join(dir, "veronica.anterior"), "--version").Output()
	if err != nil || string(prev) != "veronica v9.9.9\n" {
		t.Errorf("previous %q %v", prev, err)
	}
}

// The PATH advice names the file the person's shell really reads.
func TestInstallScript_PathAdviceFollowsTheShell(t *testing.T) {
	for shell, want := range map[string]string{
		"/bin/zsh": ".zshrc", "/usr/bin/fish": "fish_add_path", "/bin/bash": ".bash", "": ".profile",
	} {
		_, out, err := installIn(t, t.TempDir(), program, "", "SHELL="+shell)
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("%q: %v\n%s", shell, err, out)
		}
	}
}
