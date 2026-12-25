package cli

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/remote"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/backbar-dev/cli/internal/runx"
)

var aliasRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Target is the server a server repo deploys to, as backbar reads it.
type Target struct {
	Host        string `json:"host"`
	Restricted  bool   `json:"restricted_mode"`
	Source      string `json:"inventory_source"`
	Alias       string `json:"alias"`
	AliasSource string `json:"alias_source"`
	Configured  bool   `json:"alias_configured"`
}

// resolveTarget works out the alias backbar reads the server through: the
// --ssh-alias flag, then $BACKBAR_SSH_ALIAS, then the inventory's host with
// "-admin" in restricted mode. It never tries an alias the user has not
// configured, and never a second one.
func resolveTarget(ctx context.Context, root, flag string) (Target, *errs.Error) {
	var t Target
	if h, err := repo.ReadHost(root); err == nil {
		t.Host, t.Restricted, t.Source = h.Name, h.Restricted, h.Source
		t.Alias, t.AliasSource = h.AdminAlias(), "inventory"
	}
	if env := os.Getenv("BACKBAR_SSH_ALIAS"); env != "" {
		t.Alias, t.AliasSource = env, "BACKBAR_SSH_ALIAS"
	}
	if flag != "" {
		t.Alias, t.AliasSource = flag, "--ssh-alias"
	}
	if t.Alias == "" {
		return t, errs.New(errs.InventoryUnreadable,
			"Pass --ssh-alias with the server's admin alias, or ask the owner which alias to use.",
			"neither ansible/inventory.yml nor ansible/hosts names a host under [servers]")
	}
	if !aliasRe.MatchString(t.Alias) {
		return t, errs.New(errs.Usage, "An alias is a name from ~/.ssh/config, such as myserver-admin.", "%q is not an SSH alias", t.Alias)
	}
	t.Configured = remote.AliasConfigured(ctx, t.Alias)
	if !t.Configured {
		return t, errs.New(errs.SSHAliasUnknown,
			"Ask the owner for the exact alias and key, and add the Host block to ~/.ssh/config. Do not try other names.",
			"~/.ssh/config has no Host block for %s", t.Alias)
	}
	return t, nil
}

// tilde shortens a path under the home directory for display.
func tilde(p string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

func expandTilde(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func git(ctx context.Context, dir string, args ...string) (string, bool) {
	return runx.Git(ctx, dir, args...)
}

func declarationError(err error) *errs.Error {
	return errs.New(errs.ChecksFailed, "Start with the first problem in backbar.yaml. One change can fix several errors. Run backbar lint again in the app directory.", "%v", err)
}

// detect wraps repo.Detect for the commands.
func detect(ctx context.Context, dir string) (repo.Info, *errs.Error) {
	info, err := repo.Detect(ctx, dir)
	if _, ok := err.(repo.ManifestError); ok {
		return info, declarationError(err)
	}
	if err != nil {
		return info, errs.New(errs.Usage, "Pass --dir with an existing directory.", "%v", err)
	}
	return info, nil
}

// Read-only commands can describe a project that is being repaired. Before
// handing control to the project, apply the same offline checks as lint.
func detectForHandoff(ctx context.Context, dir string) (repo.Info, *errs.Error) {
	info, e := detect(ctx, dir)
	if e == nil && info.Manifest == repo.AppManifest {
		if _, err := lintFile(filepath.Join(info.Root, info.Manifest)); err != nil {
			return info, declarationError(err)
		}
	}
	return info, e
}

// A declared Block site is deployed as an app but still edited with Hugo.
func isDeclaredSite(info repo.Info) bool {
	return info.Manifest == repo.AppManifest && exists(info.Root, "site.yaml") && exists(info.Root, "hugo.toml")
}

func exists(root string, rel ...string) bool {
	_, err := os.Stat(filepath.Join(append([]string{root}, rel...)...))
	return err == nil
}
