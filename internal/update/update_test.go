package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeHub serves one release like GitHub does.
type fakeHub struct {
	tag, notes string
	binary     []byte
	sum        string // overrides the real checksum
	status     int    // of the "latest release" call
	calls      int
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/releases/latest":
		h.calls++
		if h.status != 0 {
			w.WriteHeader(h.status)
			return
		}
		fmt.Fprintf(w, `{"tag_name":%q,"body":%q}`, h.tag, h.notes)
	case r.URL.Path == "/dl/"+h.tag+"/SHA256SUMS":
		sum := h.sum
		if sum == "" {
			sum = fmt.Sprintf("%x", sha256.Sum256(h.binary))
		}
		fmt.Fprintf(w, "%s  veronica_darwin_arm64\n%s  veronica_linux_amd64\n", strings.Repeat("0", 64), sum)
	case r.URL.Path == "/dl/"+h.tag+"/veronica_linux_amd64":
		w.Write(h.binary)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type rig struct {
	u      *Updater
	hub    *fakeHub
	exe    string
	now    time.Time
	onDisk string // version of the program installed
}

func newRig(t *testing.T, current string) *rig {
	t.Helper()
	r := &rig{hub: &fakeHub{tag: "v0.2.0", notes: "novidades", binary: []byte("novo")}, now: time.Unix(1_800_000_000, 0)}
	srv := httptest.NewServer(r.hub)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	r.exe = filepath.Join(dir, "veronica")
	if err := os.WriteFile(r.exe, []byte("antigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.u = New(current, filepath.Join(dir, "config"))
	r.u.exe, r.u.api, r.u.download = r.exe, srv.URL+"/api", srv.URL+"/dl"
	r.u.goos, r.u.goarch = "linux", "amd64"
	r.u.now = func() time.Time { return r.now }
	r.onDisk = current
	r.u.version = func(_ context.Context, path string) (string, error) {
		if path == r.exe {
			return "veronica " + r.onDisk + "\n", nil
		}
		return "veronica " + r.hub.tag + "\n", nil
	}
	return r
}

func (r *rig) check(t *testing.T, force bool) *Release {
	t.Helper()
	rel, err := r.u.Check(context.Background(), force)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCheck_NewerRelease(t *testing.T) {
	r := newRig(t, "v0.1.9")
	rel := r.check(t, false)
	if rel == nil || rel.Version != "v0.2.0" || rel.Notes != "novidades" {
		t.Fatalf("rel %+v", rel)
	}
}

func TestCheck_SameOrOlderIsNothing(t *testing.T) {
	for _, current := range []string{"v0.2.0", "v0.10.0", "v1.0.0"} {
		if rel := newRig(t, current).check(t, false); rel != nil {
			t.Errorf("%s: offered %s", current, rel.Version)
		}
	}
}

// A local build never asks GitHub; /update says why.
func TestCheck_LocalBuild(t *testing.T) {
	for _, current := range []string{"", "8b2b7c3", "v0.1.0+dirty", "v0.0.0-2026-abc"} {
		r := newRig(t, current)
		if rel := r.check(t, false); rel != nil || r.hub.calls != 0 {
			t.Errorf("%q: rel %v calls %d", current, rel, r.hub.calls)
		}
		if _, err := r.u.Check(context.Background(), true); !errors.Is(err, ErrLocalBuild) {
			t.Errorf("%q: forced err %v", current, err)
		}
	}
}

func TestCheck_AtMostEverySixHours(t *testing.T) {
	r := newRig(t, "v0.1.0")
	r.check(t, false)
	r.now = r.now.Add(5 * time.Hour)
	if rel := r.check(t, false); rel == nil || r.hub.calls != 1 {
		t.Fatalf("remembered: rel %v calls %d", rel, r.hub.calls)
	}
	r.check(t, true) // /update always asks
	r.now = r.now.Add(7 * time.Hour)
	r.check(t, false)
	if r.hub.calls != 3 {
		t.Errorf("calls %d", r.hub.calls)
	}
}

func TestCheck_NoReleaseAndErrors(t *testing.T) {
	r := newRig(t, "v0.1.0")
	r.hub.status = http.StatusNotFound
	if rel := r.check(t, true); rel != nil {
		t.Errorf("no release yet: %v", rel)
	}
	r.hub.status = http.StatusForbidden // rate limit
	if _, err := r.u.Check(context.Background(), true); err == nil {
		t.Error("no error on 403")
	}
	r.hub.status, r.hub.tag = 0, "nightly"
	if rel := r.check(t, true); rel != nil {
		t.Errorf("odd tag: %v", rel)
	}
}

func TestDecline_IsRememberedPerVersion(t *testing.T) {
	r := newRig(t, "v0.1.0")
	r.check(t, false)
	if r.u.Declined("v0.2.0") {
		t.Fatal("declined before asking")
	}
	if err := r.u.Decline("v0.2.0"); err != nil {
		t.Fatal(err)
	}
	r.check(t, true) // a new check keeps the answer
	if !r.u.Declined("v0.2.0") || r.u.Declined("v0.3.0") {
		t.Error("wrong memory of the refusal")
	}
}

func leftovers(t *testing.T, exe string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(filepath.Dir(exe), ".veronica-update-*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestApply_ReplacesAndKeepsThePrevious(t *testing.T) {
	r := newRig(t, "v0.1.0")
	if err := r.u.Apply(context.Background(), "v0.2.0"); err != nil {
		t.Fatal(err)
	}
	if read(t, r.exe) != "novo" || read(t, r.exe+".anterior") != "antigo" {
		t.Errorf("exe %q previous %q", read(t, r.exe), read(t, r.exe+".anterior"))
	}
	fi, err := os.Stat(r.exe)
	if err != nil || fi.Mode().Perm() != 0o755 || len(leftovers(t, r.exe)) != 0 {
		t.Errorf("mode %v err %v leftovers %v", fi.Mode(), err, leftovers(t, r.exe))
	}
}

func TestApply_FailuresLeaveTheProgramAlone(t *testing.T) {
	for name, breaks := range map[string]func(*rig){
		"checksum":    func(r *rig) { r.hub.sum = strings.Repeat("a", 64) },
		"no download": func(r *rig) { r.u.goarch = "riscv64" },
		"does not run": func(r *rig) {
			r.u.version = func(context.Context, string) (string, error) { return "", errors.New("exec format error") }
		},
		"other version": func(r *rig) {
			r.u.version = func(context.Context, string) (string, error) { return "veronica v0.0.1\n", nil }
		},
		"newer already installed": func(r *rig) { r.onDisk = "v0.3.0" },
		"not newer":               func(r *rig) { r.u.current = "v0.3.0" },
	} {
		r := newRig(t, "v0.1.0")
		breaks(r)
		err := r.u.Apply(context.Background(), "v0.2.0")
		if err == nil || read(t, r.exe) != "antigo" || len(leftovers(t, r.exe)) != 0 {
			t.Errorf("%s: err %v exe %q leftovers %v", name, err, read(t, r.exe), leftovers(t, r.exe))
		}
	}
}

func TestApply_RefusesAVersionThatIsNotOne(t *testing.T) {
	r := newRig(t, "v0.1.0")
	if err := r.u.Apply(context.Background(), "../../etc"); err == nil {
		t.Fatal("accepted")
	}
}

// A window left open must not undo what another one installed.
func TestApply_AlreadyInstalledKeepsTheRollbackCopy(t *testing.T) {
	r := newRig(t, "v0.1.0")
	if err := r.u.Apply(context.Background(), "v0.2.0"); err != nil {
		t.Fatal(err)
	}
	r.onDisk = "v0.2.0"
	if err := r.u.Apply(context.Background(), "v0.2.0"); err != nil {
		t.Fatal(err)
	}
	if read(t, r.exe+".anterior") != "antigo" || read(t, r.exe) != "novo" {
		t.Errorf("previous %q", read(t, r.exe+".anterior"))
	}
}

// An update cut between its two steps leaves both names on one file.
func TestKeepPrevious_SameFile(t *testing.T) {
	r := newRig(t, "v0.1.0")
	if err := os.Link(r.exe, r.exe+".anterior"); err != nil {
		t.Fatal(err)
	}
	if err := r.u.Apply(context.Background(), "v0.2.0"); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(r.exe + "*")
	if read(t, r.exe+".anterior") != "antigo" || len(left) != 2 {
		t.Errorf("previous %q files %v", read(t, r.exe+".anterior"), left)
	}
}

// Offline or refused, the next openings wait the six hours too.
func TestCheck_AFailureAlsoWaits(t *testing.T) {
	r := newRig(t, "v0.1.0")
	r.hub.status = http.StatusForbidden
	if _, err := r.u.Check(context.Background(), false); err == nil {
		t.Fatal("no error")
	}
	if rel := r.check(t, false); rel != nil || r.hub.calls != 1 {
		t.Errorf("rel %v calls %d", rel, r.hub.calls)
	}
}

// A program that does not run is replaced, never kept over a good copy.
func TestApply_BrokenProgramDoesNotReplaceTheRollbackCopy(t *testing.T) {
	r := newRig(t, "v0.1.0")
	if err := os.WriteFile(r.exe+".anterior", []byte("boa"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.u.version = func(_ context.Context, path string) (string, error) {
		if path == r.exe {
			return "", errors.New("exec format error")
		}
		return "veronica v0.2.0\n", nil
	}
	if err := r.u.Apply(context.Background(), "v0.2.0"); err != nil {
		t.Fatal(err)
	}
	if read(t, r.exe+".anterior") != "boa" || read(t, r.exe) != "novo" {
		t.Errorf("previous %q", read(t, r.exe+".anterior"))
	}
}
