package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/repo"
)

// GuideResult is the output of backbar guide.
type GuideResult struct {
	Starters    []Starter `json:"starters"`
	Topic       string    `json:"topic"`
	ProjectType string    `json:"project_type"`
	Topics      []string  `json:"topics"`
	Text        string    `json:"text"`
}

const otherAppHint = "For other apps, follow the author's guide and check backbar.yaml with backbar lint. For a local image without that file, run backbar declare --help."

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

const siteIntro = `Building a Block site
Read AGENTS.md and docs/CONTENT.md where present. After changing site.yaml,
run make access. Check pages, navigation and feeds for each audience.
For template work see backbar guide block. For packs see backbar guide label.

Run backbar check before every commit. Block's make check validates
site.yaml, builds in a temporary directory by default and checks for leaks.
Use make serve to preview the site and make build to refresh public/.

For an ordinary static host, first check site.yaml. The site and every
section must already have access: public, with cms: false for the site.
If anything needs sign-in or browser editing, stop. Otherwise stage only
the contents of public/ from a fresh build. Check a direct link and its
images before switching hosts. Skip the Backbar handover below.
See “Moving a public site to a static host” in Block’s current guide.
https://github.com/backbar-dev/block/blob/main/docs/DEPLOYING.md#moving-a-public-site-to-a-static-host`

const imageHandover = `If CI publishes an image after checks pass on main, check its digest against
the release commit. Give the platform owner the reviewed backbar.yaml
and the image reference pinned by digest. The platform owner records the
decisions for each copy in backbar-decisions.yaml. Wait for the supported
server release before registration or deployment.`

const declaredAppGuide = `Working with an existing app
This app supplies backbar.yaml. Follow the app's own instructions to run
it and test a real task with fictional data. Run backbar lint from the
directory containing backbar.yaml to check the declaration offline.

` + imageHandover + `

Before installation, the operator checks the declaration and site decisions
together against the server's limits and grants. For the general introduction,
run backbar guide overview.` + guideFooter

var guides = map[string]string{
	"engineering": engineeringGuide,
	"gas":         "Maintaining Gas, the Go app template\n" + gasGuide + maintain,
	"block":       "Maintaining Block, the static site template\n" + blockGuide + maintain,
	"label":       "Maintaining Label and brand packs\n" + labelGuide + maintain,
	"circuit":     "Maintaining Circuit, the shared application API\n" + circuitGuide + maintain,
	"machine":     "Maintaining Machine, the server platform\n" + machineGuide + maintain,
	"interlock":   "Maintaining Interlock\n" + interlockGuide + maintain,
	"induction":   "Maintaining Induction, the backbar CLI\n" + inductionGuide + maintain,
	"monitor":     "Maintaining Monitor and Monitor Collector\n" + monitorGuide + maintain,
	"examples":    "Building examples and demos\n" + examplesGuide + learn,

	"overview": `backbar is the command line for Backbar's servers, apps and static sites. It
wraps the scripts each repository already carries, so those scripts remain the
source of truth, and it gives them one stable interface for coding agents.
Run backbar guide inside a repository for the guidance that applies to it, or
choose a topic. Use app for a Gas app, site for a Block site or server for
a server repository. For other apps, follow the author's guide for setup
and tests.

` + existingImage + `

Use gas, block, label, circuit, machine, interlock, induction, monitor or
examples for maintenance. Use engineering for the shared workflow, security
for safety rules and empty for starting a project.` + guideFooter,

	"app": `Building a Gas app
Read AGENTS.md and docs/DECISIONS.md where present. After route changes,
run make generate and check both allowed and denied users. For template
work see backbar guide gas. For shared styling see backbar guide label.

Run backbar check before every commit. It runs the app's own checks: make ci
where the Makefile has it, and otherwise make test, make lint and make
check-generated. For a new app, run backbar init --plan first. Use the questions
to agree on the app's records, contact and time zone. Review scripts/init.sh
and preview the answers after -- before running setup without --plan.

Try the business rule locally
Use backbar context --json to find the local commands in result.local_commands.
In Gas, start the preview with make run and open http://127.0.0.1:8080/.
Run make test in a second terminal. If make doctor reports only that
Docker is missing or stopped, both commands still work. You need Docker
to build the image and run make ci in full.

Try a real task with fictional data. Save a record, reopen it and check
what each role sees. The README explains how to switch roles in the
local preview. For room hire, try a group leaving at 11 am and a
second group starting at 11.30 am with 45 minutes of setup. Ask whether
the 15 minutes of overlap matters. Restart the preview and reopen
both records.

Choose a host
In Gas, make image builds a local image. For an offline trial, follow
“Deploying” in your README before moving to a server.

For a separate Linux host with Docker, follow docs/STANDALONE.md. Use the
deployment files from the repository that published the image and pin it
by digest. Confirm a saved record survives a container replacement. Skip
the Backbar handover below.

Hand over to a Backbar operator
For a first deployment, read docs/DEPLOYING.md. Agree on the web address,
roles and outside services with the app owner. Use setting names only and
leave out their values.

` + imageHandover + ` For an older app with
a make handover target, follow that app’s deployment guide.

The server owner signs the server change that selects the image. From the
released app commit, use a public page the app serves with X-Release.
For the Gas starter, use the home page at the real app address.
backbar deploy wait --require-2xx --url https://rooms.example.com/
Check for this commit and a successful response on that page together.
Repeat the original task on the deployed app with approved test data.

Update and roll back
Record the running release and image digest before changing anything.
Ask the operator which commit is running. Before relying on an image
rollback, check that both versions can read and write the same records.
If the Gas app includes TestReleaseData, follow “Changing the data an
app stores” in docs/RECIPES.md to run kitcompat against that commit.
Hold the release if kitcompat fails.

If compatibility is unknown, agree on a recovery plan first. Use the
same deployment process for the update. Reopen a saved record and
check the changed behaviour.

If the operator restores the previous image, verify the expected release
even when your checkout has moved on. Substitute the actual address and
previous X-Release value in this example.
backbar deploy wait --url https://rooms.example.com/ --release room-v1 --require-2xx
Check records saved before and after the update. Switching images does
not undo database writes.` + learn + guideFooter,

	"site": siteIntro + `

If the site has not been set up yet, preview scripts/init.sh with
backbar init --plan -- followed by the site options. Omit --plan to run setup.

Hand over to a Backbar operator
Read docs/DEPLOYING.md with the server owner before publishing.
Ask whether the server has a site builder and, if you want browser editing,
an editor service. A fresh Theatre checkout includes neither.
Run make snippet to print the configuration for the owner.
Automatic builds on push start once the owner connects the site.` + learn + guideFooter,

	"server": `Working on a server

` + newServerGuide + `

In the server repository, read CLAUDE.md first, then
scaffold/docs/16-working-on-a-server.md. Run backbar guide security
for the rules on access and signing.

If setup is unfinished
Preview the selected setup.sh with backbar init --plan. Run backbar init
for its checklist. For structured steps on a scaffold supporting
JSON, use backbar init --checklist --json. Read result.checklist.next and
the matching step. Leave steps marked blocked-on-human to the owner.

Check a running server
Run backbar doctor to check local tools, signing settings and the server’s
admin alias. Run backbar status to compare the selected release, the last
recorded deployment and the branch tip. Check auto-deploy.service and the
last conformance check. For a resumed deploy, see “Knowing a deploy has
finished” in scaffold/docs/16.

Follow an update
Run backbar deploy wait in the server repository. Check the commit it names.
A server update can leave an app on its previous version. Run backbar status
and look for held apps or services on that attempt. If the latest entry is a plan
or names a different commit, ask the operator for the matching record.

For a public page that returns X-Release, check the app revision separately.
Replace this example URL and release with the ones you expect.
backbar deploy wait --url https://rooms.example.org/ --release room-v2 --require-2xx
If the page needs sign-in, open it in your browser. After signing in,
compare X-Release on the successful page response in the Network panel.

Prepare a change
Use backbar check as you work. It checks server files, inventory and
Caddy routes. For copies with backbar.yaml it also checks decisions and
generated files.

A server deploys only signed commits that reach main. To prepare the
change for the owner, follow “Pushing a change” in scaffold/docs/16.
Review the whole working tree before running the preparation step.

python3 scripts/server-push check

The command stages every change and records the tree’s hash when the
checks pass.
The owner signs and pushes. Follow the update as described above.` + learn + guideFooter,

	"empty": startingGuide() + guideFooter,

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
			res := GuideResult{Starters: []Starter{}, Topics: guideTopics(), ProjectType: "unknown"}
			info, err := detect(c.Context(), a.dir)
			if err == nil {
				res.ProjectType, _ = describeProject(info)
			}
			declaredSite := isDeclaredSite(info)
			res.Topic = projectType(info.Kind)
			if declaredSite {
				res.Topic = "site"
			}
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
			if len(args) == 0 && res.Topic == "overview" && info.Kind == repo.Unknown && res.ProjectType == "app" {
				text = declaredAppGuide
			}
			if declaredSite && res.Topic == "site" {
				text = siteIntro + "\n\nHand over to a Backbar operator\n" + imageHandover + learn + guideFooter
			}
			res.Text = text
			if res.Topic == "empty" {
				res.Starters = starters
			}
			if !ok {
				emit(a, "guide", res, errs.New(errs.Usage, fmt.Sprintf("The topics are: %v.", guideTopics()), "there is no guide topic %q", res.Topic), nil)
				return done(a)
			}
			emit(a, "guide", res, nil, func(w io.Writer) { fmt.Fprintln(w, text) })
			return done(a)
		},
	}
}
