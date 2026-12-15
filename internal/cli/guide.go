package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
)

// GuideResult is the output of backbar guide.
type GuideResult struct {
	Topic       string   `json:"topic"`
	ProjectType string   `json:"project_type"`
	Topics      []string `json:"topics"`
	Text        string   `json:"text"`
}

const guideFooter = `

Every command takes --json, and its output carries schema_version. backbar
schema commands lists every command, its flags, its output fields and its
error codes. An error carries three flags. If retryable is true, the same
command may succeed later. If agent_can_remediate is true, you can fix the
cause yourself. If human_approval_required is true, stop and ask the owner.

backbar never prompts, holds no credentials and has no --force. A refusal
stands until its cause has been fixed. backbar context shows what backbar
believes this checkout can do; that list is advisory, and the real limits are
the owner's signing key and the server's own checks.`

var guides = map[string]string{
	"engineering": engineering,
	"gas":         gas,
	"block":       block,
	"label":       label,
	"circuit":     circuit,
	"machine":     machine,
	"interlock":   interlock,
	"induction":   induction,
	"monitor":     monitor,
	"examples":    examples,

	"overview": `backbar is the command line for Backbar's servers, apps and static sites. It
wraps the scripts each repository already carries, so those scripts remain the
source of truth, and it gives them one stable interface for coding agents.
Run backbar guide inside a repository for the guidance that applies to it, or
choose a topic. Use app, site or server for an installation. Use gas, block,
label, circuit, machine, interlock, induction, monitor or examples for
maintenance. Use engineering for the shared workflow, security for safety
rules and empty for starting a project.` + guideFooter,

	"app": `Building a Gas app
Read AGENTS.md and docs/DECISIONS.md where present. After route changes,
run make generate and check both allowed and denied users. For template
work see backbar guide gas. For shared styling see backbar guide label.

Run backbar check before every commit. It runs the app's own checks: make ci
where the Makefile has it, and otherwise make test, make lint and make
check-generated. If the app has not been set up yet, backbar init hands over
to scripts/init.sh; pass the answers after --, for example
backbar init --plan -- --name rota --title Rota --data-class none.
Review the planned arguments. Omit --plan to run setup.

Use backbar context --json to find the local commands in result.local_commands.
Run the prerequisite checks and start the preview. Try a real task with
fictional data. Save a record, reopen it and check what each role sees.

For a first deployment, read docs/DEPLOYING.md. Ask the app owner who
should have each role and where the app should live. Draft a short note
for the platform owner with the repository URL, requested web address,
role assignments and setting names from deploy/apps/<name>/.env.example.
Leave out all values. Ask the owner to review the note before sending it.

When CI publishes the image, give the platform owner the release commit.
The server owner signs the server change that selects the image. From the
released commit, run backbar deploy wait --url https://rota.example.com/readyz
with the real app address. It checks for this commit in X-Release.
Repeat the original task on the deployed app with approved test data.` + learn + guideFooter,

	"site": `Building a Block site
Read AGENTS.md and docs/CONTENT.md where present. After changing site.yaml,
run make access. Check pages, navigation and feeds for each audience.
For template work see backbar guide block. For packs see backbar guide label.

Run backbar check before every commit. It runs make check, which validates
site.yaml, builds the site and looks for leaks. If the site has not been set up
yet, preview scripts/init.sh with backbar init --plan -- followed by the
site options. Omit --plan to run setup.

The server rebuilds the site when a commit reaches its main branch. A new site
is added to a server by its owner, who pastes the snippet from make snippet
into the server repo.` + learn + guideFooter,

	"server": `This is a server repo. Read its CLAUDE.md first, then the scaffold's docs/16,
which explains how to work on a server safely. Read backbar guide security as
well.

Run backbar doctor first. It checks this machine's tools and signing settings,
and it checks that the server answers through its admin alias. backbar status
shows the commit the server is running against the origin's tip, the last
deploy's result and the last conformance check. backbar check runs the
server-files check, the inventory check and the Caddy route drift check before
a commit. Preview the selected setup.sh with backbar init --plan. Run
backbar init for its checklist. For structured steps on a scaffold supporting
JSON, use backbar init --checklist --json. Read result.checklist.next and
the matching step. Leave steps marked blocked-on-human to the owner.

A server deploys only signed commits that reach main. An agent prepares the
change and the owner signs and pushes it. Once it is pushed, backbar deploy
wait waits until the release tree points at the new commit.` + learn + guideFooter,

	"empty": `This directory is empty. A person chooses the template and creates the
repository from it: the app template for a Go app, the site template for a
static site, or the server template for a new server. Once the repository has
been cloned here, run backbar init and backbar guide again.` + guideFooter,

	"security": `backbar holds no credentials. It uses the git, ssh and gh sign-ins already set
up on this machine, and it runs ssh in batch mode, so ssh fails rather than
asks for a passphrase.

backbar never signs a commit. A server deploys only signed commits, and the
signature is the owner's approval of the release. An agent may prepare a
change, but the owner signs and pushes it.

backbar never edits a .env file on a server and never puts a secret on a
command line, because auditd records the arguments of every command run on
the box. An app's settings are changed with scripts/set-app-secret.sh, which
writes them into SOPS in the server repo.

Everything backbar sends to a server is a fixed, read-only script. The script
reads links, files and unit state, and it uses sudo -n only in front of cat,
journalctl and true. If a step needs more than read access, a person does it.

In restricted mode, backbar reads through the server's admin alias. If the
alias does not work, ask the owner for the exact alias and key. Never try a
run of user names or keys, because fail2ban bans the address after a few
failures.

Never run docker compose from /opt/deploy, run a deploy by hand or start a
host play without the owner's agreement. The scaffold's docs/16 explains why.`,
}

func guideTopics() []string {
	t := make([]string, 0, len(guides))
	for k := range guides {
		t = append(t, k)
	}
	sort.Strings(t)
	return t
}

func guideCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:       "guide [topic]",
		Short:     "Read project guidance, the shared engineering workflow or safety rules",
		Long:      "Run inside a checkout for automatic guidance or choose a topic.\n\nTopics: " + strings.Join(guideTopics(), ", "),
		ValidArgs: guideTopics(),
		Example:   "  backbar guide engineering\n  backbar guide label\n  backbar guide security",
		Args:      cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			res := GuideResult{Topics: guideTopics(), ProjectType: "unknown"}
			info, err := detect(c.Context(), a.dir)
			if err == nil {
				res.ProjectType = projectType(info.Kind)
			}
			res.Topic = res.ProjectType
			if len(args) == 0 && info.IsGit {
				if origin, ok := git(c.Context(), info.Root, "config", "--local", "--get", "remote.origin.url"); ok {
					if topic := originTopic(origin); topic != "" {
						res.Topic = topic
					}
				}
			}
			if _, ok := guides[res.Topic]; !ok {
				res.Topic = "overview"
			}
			if len(args) == 1 {
				res.Topic = args[0]
			}
			text, ok := guides[res.Topic]
			res.Text = text
			if !ok {
				emit(a, "guide", res, errs.New(errs.Usage, fmt.Sprintf("The topics are: %v.", guideTopics()), "there is no guide topic %q", res.Topic), nil)
				return done(a)
			}
			emit(a, "guide", res, nil, func(w io.Writer) { fmt.Fprintln(w, text) })
			return done(a)
		},
	}
}
