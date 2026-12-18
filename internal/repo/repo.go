// Package repo works out what kind of repository backbar is standing in, and
// reads the few facts it needs from it.
//
// It reads; it never writes. From a server repo's inventory it reads only the
// host's name and whether the server runs in restricted mode, never any other
// value, because an inventory kept off the repo (ansible/hosts) can hold
// secrets.
package repo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/backbar-dev/cli/internal/runx"
)

// AppManifest is the declaration used by current Gas projects and offline lint.
const AppManifest = "backbar.yaml"

// Kind is the kind of repository.
type Kind string

const (
	Server  Kind = "server"  // a server repo: scaffold/ submodule, apps/, docker-compose.yml
	App     Kind = "app"     // an app made from the app template: backbar.yaml and go.mod
	Static  Kind = "static"  // a static site made from the site template: site.yaml and hugo.toml
	Empty   Kind = "empty"   // an empty directory, or a repository with no files yet
	Unknown Kind = "unknown" // anything else
)

// Info describes the repository.
type Info struct {
	Root        string `json:"root"`
	Kind        Kind   `json:"kind"`
	IsGit       bool   `json:"is_git"`
	Initialised bool   `json:"initialised"`
	// Manifest is the selected app or site file, already listed in Evidence.
	Manifest string `json:"-"`
	// Evidence lists the files that decided the kind.
	Evidence []string `json:"evidence"`
}

func exists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, rel))
	return err == nil
}

// ManifestError means discovery found the project directory, but the
// declaration check failed. The directory itself is valid.
type ManifestError struct{ error }

// CheckNoLegacyManifest requires backbar.yaml and checks its sibling before
// opening the declaration. The builder and CLI must agree on a single file.
func CheckNoLegacyManifest(root string) error {
	if _, err := os.Lstat(filepath.Join(root, AppManifest)); err != nil {
		return err
	}
	_, err := os.Stat(filepath.Join(root, "app.yaml"))
	if err == nil {
		// Keep Circuit's ErrTwoDeclarations text without linking its server packages.
		return errors.New("the app's root holds both backbar.yaml and app.yaml, and an app is declared by one file: remove app.yaml, because backbar.yaml replaces it")
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func appManifest(root string) string {
	// A broken link at backbar.yaml must not select a legacy app instead.
	if _, err := os.Lstat(filepath.Join(root, AppManifest)); !os.IsNotExist(err) {
		return AppManifest
	}
	if exists(root, "app.yaml") {
		return "app.yaml"
	}
	return ""
}

// OpenLocalManifest opens only a regular file for project discovery. Check
// the opened file too, in case the directory entry changed after Lstat.
func OpenLocalManifest(path string) (*os.File, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", filepath.Base(path))
	}
	return openCheckedManifest(path, st)
}

// A replacement pipe must not wait for a writer. A replacement symlink
// must fail even when it points back to the inode we inspected.
func openCheckedManifest(path string, st os.FileInfo) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(st, opened) {
		f.Close()
		return nil, fmt.Errorf("%s changed while the CLI was opening it", filepath.Base(path))
	}
	return f, nil
}

func fileHasLine(path string, re *regexp.Regexp) bool {
	f, err := OpenLocalManifest(path)
	if err != nil {
		return false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if re.MatchString(s.Text()) {
			return true
		}
	}
	return false
}

var (
	appTemplateName  = regexp.MustCompile(`^name:\s*starterapp\s*$`)
	siteTemplateSlug = regexp.MustCompile(`^slug:\s*example-site\s*$`)
)

// Detect works out the kind of the repository containing dir.
func Detect(ctx context.Context, dir string) (Info, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Info{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return Info{}, err
	}
	if !st.IsDir() {
		return Info{}, errors.New(abs + " is not a directory")
	}
	info := Info{Root: abs, Kind: Unknown, Evidence: []string{}}
	if top, ok := runx.Output(ctx, abs, "git", runx.GitArgs("rev-parse", "--show-toplevel")...); ok && top != "" {
		info.Root, info.IsGit = top, true
	}
	root := info.Root
	manifest := appManifest(root)

	entries, _ := os.ReadDir(root)
	visible := 0
	for _, e := range entries {
		if e.Name() != ".git" && e.Name() != ".DS_Store" {
			visible++
		}
	}
	switch {
	case visible == 0:
		info.Kind = Empty
	case exists(root, "scaffold") && exists(root, "docker-compose.yml") && exists(root, "apps"):
		info.Kind, info.Initialised = Server, true
		info.Evidence = []string{"scaffold/", "docker-compose.yml", "apps/"}
		if exists(root, ".scaffold-server.yml") {
			info.Evidence = append(info.Evidence, ".scaffold-server.yml")
		}
	case manifest != "" && exists(root, "go.mod"):
		if manifest == AppManifest {
			if err := CheckNoLegacyManifest(root); err != nil {
				return info, ManifestError{err}
			}
		}
		info.Kind, info.Manifest = App, manifest
		info.Evidence = []string{manifest, "go.mod"}
		info.Initialised = !fileHasLine(filepath.Join(root, manifest), appTemplateName)
	case exists(root, "site.yaml") && exists(root, "hugo.toml"):
		info.Kind, info.Manifest = Static, "site.yaml"
		info.Evidence = []string{info.Manifest, "hugo.toml"}
		info.Initialised = !fileHasLine(filepath.Join(root, info.Manifest), siteTemplateSlug)
	}
	return info, nil
}

// Host is what backbar reads from a server repo's inventory.
type Host struct {
	Name       string `json:"name"`
	Restricted bool   `json:"restricted_mode"`
	Source     string `json:"source"`
}

// ErrNoInventory means neither inventory file names a host.
var ErrNoInventory = errors.New("no host found in ansible/inventory.yml or ansible/hosts")

// ReadHost reads the first server's name from the tracked inventory
// (ansible/inventory.yml) or, failing that, the operator's untracked
// ansible/hosts. Restricted mode is read from deploy_restricted_mode, or from
// plays connecting as the admin account.
func ReadHost(root string) (Host, error) {
	if h, ok := readYAMLInventory(filepath.Join(root, "ansible", "inventory.yml")); ok {
		return h, nil
	}
	if h, ok := readINIInventory(filepath.Join(root, "ansible", "hosts")); ok {
		return h, nil
	}
	return Host{}, ErrNoInventory
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "true" || s == "yes" || s == "1"
	}
	return false
}

func readYAMLInventory(path string) (Host, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Host{}, false
	}
	var doc struct {
		All struct {
			Hosts    map[string]map[string]any `yaml:"hosts"`
			Children map[string]struct {
				Hosts map[string]map[string]any `yaml:"hosts"`
			} `yaml:"children"`
		} `yaml:"all"`
	}
	if yaml.Unmarshal(b, &doc) != nil {
		return Host{}, false
	}
	pick := func(hosts map[string]map[string]any) (Host, bool) {
		names := make([]string, 0, len(hosts))
		for n := range hosts {
			names = append(names, n)
		}
		if len(names) == 0 {
			return Host{}, false
		}
		sort.Strings(names)
		vars := hosts[names[0]]
		r := truthy(vars["deploy_restricted_mode"]) || vars["ansible_user"] == "admin"
		return Host{Name: names[0], Restricted: r, Source: "ansible/inventory.yml"}, true
	}
	if c, ok := doc.All.Children["servers"]; ok {
		if h, ok := pick(c.Hosts); ok {
			return h, true
		}
	}
	return pick(doc.All.Hosts)
}

var iniHost = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.-]*)(\s|$)`)

// readINIInventory reads the first host under [servers] and whether the
// server is in restricted mode. It never keeps any other value.
func readINIInventory(path string) (Host, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Host{}, false
	}
	defer f.Close()
	var h Host
	section := ""
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		fields := strings.Fields(line)
		switch section {
		case "servers":
			if h.Name == "" {
				if m := iniHost.FindStringSubmatch(line); m != nil {
					h.Name = m[1]
				}
				for _, f := range fields[1:] {
					if f == "deploy_restricted_mode=true" || f == "ansible_user=admin" {
						h.Restricted = true
					}
				}
			}
		case "servers:vars", "all:vars":
			if line == "deploy_restricted_mode=true" || line == "ansible_user=admin" {
				h.Restricted = true
			}
		}
	}
	if h.Name == "" {
		return Host{}, false
	}
	h.Source = "ansible/hosts"
	return h, true
}

// AdminAlias is the SSH alias backbar reads the server through: the host's
// admin alias in restricted mode (docs/05: the deploy account can run only the
// deploy wrapper there), and the host's own alias otherwise.
func (h Host) AdminAlias() string {
	if h.Restricted {
		return h.Name + "-admin"
	}
	return h.Name
}
