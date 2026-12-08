// Package update finds a newer release of Veronica and, only when asked,
// replaces the running program with it.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

const (
	apiURL      = "https://api.github.com/repos/lucas-dev3/veronica"
	downloadURL = "https://github.com/lucas-dev3/veronica/releases/download"

	checkEvery   = 6 * time.Hour
	checkTimeout = 10 * time.Second
	applyTimeout = 5 * time.Minute

	maxAnswer = 1 << 20
	maxBinary = 200 << 20
	maxNotes  = 4000
)

// ErrLocalBuild is a program that was not built from a release.
var ErrLocalBuild = errors.New("esta é uma compilação local: não há atualização automática")

// releaseTag is the only shape of version that updates: vX.Y.Z.
var releaseTag = regexp.MustCompile(`^v(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// Release is a published version.
type Release struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
}

type state struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    Release   `json:"latest"`
	Declined  string    `json:"declined"`
}

// Updater checks and installs releases.
type Updater struct {
	current, exe, statePath string
	api, download           string
	goos, goarch            string
	client                  *http.Client
	now                     func() time.Time
	version                 func(ctx context.Context, path string) (string, error)
}

// New is the updater of the running program, at version current, keeping
// what it remembers in <base>/update.json.
func New(current, base string) *Updater {
	exe, err := os.Executable()
	if err == nil {
		if real, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = real
		}
	}
	return &Updater{
		current: current, exe: exe, statePath: filepath.Join(base, "update.json"),
		api: apiURL, download: downloadURL,
		goos: runtime.GOOS, goarch: runtime.GOARCH,
		client:  &http.Client{CheckRedirect: stayHTTPS},
		now:     time.Now,
		version: runVersion,
	}
}

func stayHTTPS(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 || via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return errors.New("redirecionamento recusado")
	}
	return nil
}

// Current is the version of the running program.
func (u *Updater) Current() string { return u.current }

// number is a comparable form of a release tag.
func number(tag string) (n [3]int, ok bool) {
	m := releaseTag.FindStringSubmatch(tag)
	if m == nil {
		return n, false
	}
	for i := range n {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	return n, true
}

// newer reports whether tag is a release after the running one.
func (u *Updater) newer(tag string) bool {
	a, ok1 := number(tag)
	b, ok2 := number(u.current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func (u *Updater) load() (s state) {
	if b, err := os.ReadFile(u.statePath); err == nil {
		if json.Unmarshal(b, &s) != nil {
			s = state{}
		}
	}
	return s
}

func (u *Updater) save(s state) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return safefile.WriteAtomic(u.statePath, b, ".update-")
}

// Check returns the newer release, or nil when there is none. Unless forced,
// GitHub is asked at most every six hours. Nothing about the user is sent.
func (u *Updater) Check(ctx context.Context, force bool) (*Release, error) {
	if _, ok := number(u.current); !ok {
		if force {
			return nil, ErrLocalBuild
		}
		return nil, nil
	}
	s := u.load()
	age := u.now().Sub(s.CheckedAt)
	if force || age < 0 || age >= checkEvery {
		latest, err := u.latest(ctx)
		s.CheckedAt = u.now() // a failure also waits for the next time
		if err == nil {
			s.Latest = latest
		}
		u.save(s) // not saved: asked again next time
		if err != nil {
			return nil, err
		}
	}
	if !u.newer(s.Latest.Version) {
		return nil, nil
	}
	rel := s.Latest
	return &rel, nil
}

// latest asks for the latest release; a repository without one answers the
// zero Release.
func (u *Updater) latest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	body, status, err := u.get(ctx, u.api+"/releases/latest")
	if status == http.StatusNotFound {
		return Release{}, nil
	}
	if err != nil {
		return Release{}, fmt.Errorf("não foi possível procurar versão nova: %w", err)
	}
	defer body.Close()
	var answer struct {
		Tag  string `json:"tag_name"`
		Body string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxAnswer)).Decode(&answer); err != nil {
		return Release{}, fmt.Errorf("resposta inesperada do GitHub: %w", err)
	}
	if notes := []rune(answer.Body); len(notes) > maxNotes {
		answer.Body = string(notes[:maxNotes]) + "…"
	}
	return Release{Version: answer.Tag, Notes: answer.Body}, nil
}

// get is a GET that only answers a body on 200.
func (u *Updater) get(ctx context.Context, url string) (io.ReadCloser, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "veronica")
	res, err := u.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, res.StatusCode, fmt.Errorf("o GitHub respondeu %d", res.StatusCode)
	}
	return res.Body, res.StatusCode, nil
}

// Declined reports whether the user said no to this version.
func (u *Updater) Declined(version string) bool { return u.load().Declined == version }

// Decline remembers that the user said no to this version.
func (u *Updater) Decline(version string) error {
	s := u.load()
	s.Declined = version
	return u.save(s)
}

// Apply installs the release: it downloads it beside the program, checks the
// checksum and that it runs, keeps the current one as "<programa>.anterior"
// and swaps them in one step. On any error the program stays as it was.
// Errors are pt-BR.
func (u *Updater) Apply(ctx context.Context, version string) error {
	if !u.newer(version) {
		return fmt.Errorf("a versão %q não é mais nova que a atual", version)
	}
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	if done, err := u.installed(ctx, version); done || err != nil {
		return err
	}
	asset := "veronica_" + u.goos + "_" + u.goarch
	want, err := u.checksum(ctx, version, asset)
	if err != nil {
		return err
	}
	dir := filepath.Dir(u.exe)
	tmp, err := os.CreateTemp(dir, ".veronica-update-*")
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("sem permissão para escrever em %s", dir)
	}
	if err != nil {
		return fmt.Errorf("preparando o download: %w", err)
	}
	defer os.Remove(tmp.Name()) // gone already once renamed
	defer tmp.Close()

	body, _, err := u.get(ctx, u.download+"/"+version+"/"+asset)
	if err != nil {
		return fmt.Errorf("baixando a versão %s: %w", version, err)
	}
	defer body.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(body, maxBinary+1))
	if err != nil {
		return fmt.Errorf("baixando a versão %s: %w", version, err)
	}
	if n > maxBinary {
		return errors.New("o arquivo baixado é grande demais")
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return errors.New("o arquivo baixado não confere com o publicado (SHA256)")
	}
	if err := errors.Join(tmp.Chmod(0o755), tmp.Close()); err != nil {
		return fmt.Errorf("gravando a versão nova: %w", err)
	}
	out, err := u.version(ctx, tmp.Name())
	if err != nil {
		return fmt.Errorf("a versão baixada não abriu: %w", err)
	}
	if strings.TrimSpace(out) != "veronica "+version {
		return fmt.Errorf("a versão baixada se apresentou como %q", strings.TrimSpace(out))
	}
	// Again: another window may have installed it during the download.
	if done, err := u.installed(ctx, version); done || err != nil {
		return err
	}
	// A program that does not run is not worth keeping over a good copy.
	if _, err := u.version(ctx, u.exe); err == nil {
		if err := keepPrevious(u.exe); err != nil {
			return fmt.Errorf("guardando a versão atual: %w", err)
		}
	}
	if err := os.Rename(tmp.Name(), u.exe); err != nil {
		return fmt.Errorf("trocando o programa: %w", err)
	}
	return nil
}

// installed looks at the program on disk, which another window or the
// installer may have replaced since this one opened: done when it is already
// at version, an error when it is past it.
func (u *Updater) installed(ctx context.Context, version string) (done bool, err error) {
	out, err := u.version(ctx, u.exe)
	if err != nil {
		return false, nil // a broken program is worth replacing
	}
	disk := strings.TrimPrefix(strings.TrimSpace(out), "veronica ")
	if disk == version {
		return true, nil
	}
	there := Updater{current: disk}
	here, ok1 := number(version)
	if _, ok2 := number(disk); ok1 && ok2 && !there.newer(version) && here != [3]int{} {
		return false, fmt.Errorf("a versão %s já está instalada: feche e abra de novo", disk)
	}
	return false, nil
}

// checksum is the published SHA256 of the asset.
func (u *Updater) checksum(ctx context.Context, version, asset string) (string, error) {
	body, _, err := u.get(ctx, u.download+"/"+version+"/SHA256SUMS")
	if err != nil {
		return "", fmt.Errorf("lendo as somas da versão %s: %w", version, err)
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, maxAnswer))
	if err != nil {
		return "", fmt.Errorf("lendo as somas da versão %s: %w", version, err)
	}
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("a versão %s não tem programa para este computador (%s)", version, asset)
}

// keepPrevious leaves a second name for the program, so it survives the
// rename that replaces it. The name is put in place in one step and the
// program itself is never written to.
func keepPrevious(exe string) error {
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".veronica-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already once renamed
	defer tmp.Close()
	// A hard link needs a free name.
	if err := os.Remove(tmp.Name()); err != nil {
		return err
	}
	if os.Link(exe, tmp.Name()) != nil { // a file system without hard links
		data, err := os.ReadFile(exe)
		if err != nil {
			return err
		}
		if err := os.WriteFile(tmp.Name(), data, 0o755); err != nil {
			return err
		}
	}
	// Renaming over another name of the same file does nothing.
	previous := exe + ".anterior"
	if err := os.Remove(previous); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(tmp.Name(), previous)
}

func runVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}
