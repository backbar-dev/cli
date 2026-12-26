package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/localfile"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/backbar-dev/cli/internal/runx"
)

// Capability is one thing backbar believes this checkout can do.
type Capability struct {
	Name     string `json:"name"`
	Believed bool   `json:"believed"`
	Basis    string `json:"basis"`
}

// LocalCommand describes a declared target relative to Repo.Root.
type LocalCommand struct {
	Purpose string   `json:"purpose"`
	Command []string `json:"command"`
}

func localCommands(info repo.Info) []LocalCommand {
	commands := []LocalCommand{}
	if info.Kind != repo.App && info.Kind != repo.Static {
		return commands
	}
	targets := makeTargets(info.Root)
	add := func(purpose, target string) {
		if targets[target] {
			commands = append(commands, LocalCommand{Purpose: purpose, Command: []string{"make", target}})
		}
	}
	add("prerequisites", "doctor")
	if info.Kind == repo.App && targets["run"] {
		add("preview", "run")
	} else {
		add("preview", "serve")
	}
	for _, target := range checkTargets(info.Kind, targets) {
		add("check", target)
	}
	if info.Kind == repo.App {
		add("image", "image")
	}
	return commands
}

// ContextResult is the output of backbar context.
type ContextResult struct {
	Repo          repo.Info      `json:"repo"`
	ProjectType   string         `json:"project_type"` // server, app, site, empty or unknown
	Name          string         `json:"name"`
	TargetServer  *Target        `json:"target_server"`
	SigningKey    bool           `json:"signing_key_configured"`
	LocalCommands []LocalCommand `json:"local_commands"`
	Capabilities  []Capability   `json:"capabilities"`
	Advisory      bool           `json:"advisory"`
	AdvisoryNote  string         `json:"advisory_note"`
}

const advisoryNote = "These capabilities are backbar's belief from the repository's kind, the signing settings and the SSH configuration. They are advisory only: the enforcement boundary is the owner's signing key, the server's signature check and its access rules, never this CLI."

func projectType(k repo.Kind) string {
	if k == repo.Static {
		return "site"
	}
	return string(k)
}

// A valid declaration identifies an app even without a template. It says
// nothing about the checkout's tools, setup scripts or publishing rights.
func describeProject(info repo.Info) (kind, name string) {
	if info.Kind == repo.Unknown || info.Manifest == repo.AppManifest {
		path := filepath.Join(info.Root, repo.AppManifest)
		if doc, err := lintFile(path); err == nil {
			name, _ = doc["name"].(string)
			return string(repo.App), name
		}
	}
	return projectType(info.Kind), ""
}

// yamlScalar reads a top-level "key: value" line without parsing the rest.
func yamlScalar(path, key string) string {
	f, err := localfile.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), key+":"); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

func signingConfigured(ctx context.Context, dir string) bool {
	sign, _, key := runx.GitSigning(ctx, dir)
	return sign && key != ""
}

func readContext(ctx context.Context, dir, aliasFlag string) (ContextResult, error) {
	res := ContextResult{LocalCommands: []LocalCommand{}, Capabilities: []Capability{}, Advisory: true, AdvisoryNote: advisoryNote}
	info, e := detect(ctx, dir)
	res.Repo = info
	if e != nil {
		res.ProjectType = projectType(info.Kind)
		return res, e
	}
	res.ProjectType, res.Name = describeProject(info)
	res.LocalCommands = localCommands(info)
	res.SigningKey = info.IsGit && signingConfigured(ctx, info.Root)
	_, hasRemote := git(ctx, info.Root, "remote", "get-url", "origin")
	hasRemote = hasRemote && info.IsGit

	capab := func(name string, b bool, basis string) {
		res.Capabilities = append(res.Capabilities, Capability{name, b, basis})
	}
	switch info.Kind {
	case repo.App:
		// Keep the template's best-effort name for legacy or incomplete manifests.
		if res.Name == "" {
			res.Name = yamlScalar(filepath.Join(info.Root, info.Manifest), "name")
		}
		// Adding a declaration preserves Block's site checks. It does not
		// install the image publishing workflow that comes with Gas.
		capab("publish_image", hasRemote && !isDeclaredSite(info), "image publication needs an origin remote and a CI workflow that publishes the image")
		capab("request_deployment", hasRemote, "a deployment is requested by proposing the new digest to the server repo; the server's owner signs it")
		capab("approve_capabilities", false, "an app's permissions are approved in the server repo, by the owner's signature")
		capab("modify_infrastructure", false, "an app repo holds no infrastructure")
	case repo.Static:
		res.Name = yamlScalar(filepath.Join(info.Root, info.Manifest), "slug")
		capab("publish_image", false, "a static site is built on the server; it has no image")
		capab("request_deployment", hasRemote, "a site is published when a commit reaches its main branch and the server rebuilds it")
		capab("approve_capabilities", false, "a site's access is approved in the server repo, by the owner's signature")
		capab("modify_infrastructure", false, "a site repo holds no infrastructure")
	case repo.Server:
		alias := false
		if t, te := resolveTarget(ctx, info.Root, aliasFlag); t.Alias != "" {
			tt := t
			res.TargetServer = &tt
			res.Name = t.Host
			alias = te == nil
		}
		capab("publish_image", false, "a server repo publishes no image")
		capab("request_deployment", res.SigningKey && hasRemote, "a server deploys signed commits that reach main; this needs a signing key in git's settings and an origin remote")
		capab("approve_capabilities", res.SigningKey, "an approval is the owner's signature on the server repo commit; this needs a signing key in git's settings, and the key must be the owner's")
		capab("modify_infrastructure", res.SigningKey && alias, "host changes go through signed commits and, for a play, the admin alias; this needs both")
	default:
		if res.ProjectType == string(repo.App) {
			capab("publish_image", false, "check the app's build instructions to see how it publishes images")
			capab("request_deployment", false, "give the operator the reviewed backbar.yaml and the published image reference pinned by digest")
		} else {
			capab("publish_image", false, "nothing to publish yet")
			capab("request_deployment", false, "nothing to deploy yet")
		}
		capab("approve_capabilities", false, "no server repo here")
		capab("modify_infrastructure", false, "no server repo here")
	}
	return res, nil
}

func contextCmd(a *app) *cobra.Command {
	var alias string
	c := &cobra.Command{
		Use:   "context",
		Short: "Show the project type, its name, the target server and what this checkout can do (advisory)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			res, err := readContext(c.Context(), a.dir, alias)
			emit(a, "context", res, errs.From(err), func(w io.Writer) { printContext(w, res) })
			return done(a)
		},
	}
	c.Flags().StringVar(&alias, "ssh-alias", "", "the server's admin alias (default: the inventory's host, with -admin in restricted mode)")
	return c
}

func printContext(w io.Writer, r ContextResult) {
	fmt.Fprintf(w, "Project: %s %s (%s)\n", r.ProjectType, r.Name, tilde(r.Repo.Root))
	if r.TargetServer != nil {
		fmt.Fprintf(w, "Target server: %s through %s (configured: %v)\n", r.TargetServer.Host, r.TargetServer.Alias, r.TargetServer.Configured)
	}
	for _, step := range r.LocalCommands {
		fmt.Fprintf(w, "  Local %-15s %s\n", step.Purpose, strings.Join(step.Command, " "))
	}
	for _, c := range r.Capabilities {
		fmt.Fprintf(w, "  %-22s %-5v %s\n", c.Name, c.Believed, c.Basis)
	}
	fmt.Fprintln(w, r.AdvisoryNote)
}
