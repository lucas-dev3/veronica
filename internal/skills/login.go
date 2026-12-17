package skills

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// claudeDir is the name of claude's own folder in the person's home.
const claudeDir = ".claude"

// login identifies who a claude folder is signed in as; the zero value is
// nobody (or unknown).
type login struct {
	Account string `json:"accountUuid"`
	Org     string `json:"organizationUuid"`
}

// loginOf reads the login of the claude folder dir. The default folder keeps
// its state beside it (~/.claude.json), any other one inside it.
func loginOf(dir, userHome string) login {
	files := []string{filepath.Join(dir, ".claude.json")}
	if dir == filepath.Join(userHome, claudeDir) {
		files = append(files, dir+".json")
	}
	for _, f := range files {
		var st struct {
			Login login `json:"oauthAccount"`
		}
		if readJSON(f, &st) && st.Login.Account != "" {
			return st.Login
		}
	}
	return login{}
}

// Homes are the folders whose skills an account at home gets: home, then the
// claude folders in userHome (~/.claude and ~/.claude-*) signed in with the
// same login, in the same organization. Without a known login there is only
// home: a folder of somebody else's account is never added.
func Homes(home, userHome string) []string {
	if home == "" {
		return nil
	}
	out := []string{home}
	if !filepath.IsAbs(home) || !filepath.IsAbs(userHome) {
		return out
	}
	home, userHome = filepath.Clean(home), filepath.Clean(userHome)
	who := loginOf(home, userHome)
	if who == (login{}) {
		return out
	}
	seen := []string{real(home)}
	for _, d := range children(userHome) {
		name := filepath.Base(d)
		if name != claudeDir && !strings.HasPrefix(name, claudeDir+"-") {
			continue
		}
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			continue
		}
		if r := real(d); !slices.Contains(seen, r) && loginOf(d, userHome) == who {
			seen, out = append(seen, r), append(out, d)
		}
	}
	return out
}

// real is path without symlinks, or path when it cannot be resolved.
func real(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}
