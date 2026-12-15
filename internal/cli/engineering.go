package cli

import "strings"

// Origins select reading material only. They never change the detected kind,
// command capabilities, or the checks run by the repository.
func originTopic(origin string) string {
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if name, ok := strings.CutPrefix(origin, prefix); ok {
			return componentTopics[strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git")]
		}
	}
	return ""
}

var componentTopics = map[string]string{
	"backbar-dev/gas":               "gas",
	"backbar-dev/block":             "block",
	"backbar-dev/label":             "label",
	"backbar-dev/circuit":           "circuit",
	"backbar-dev/machine":           "machine",
	"backbar-dev/interlock":         "interlock",
	"backbar-dev/engineering":       "engineering",
	"backbar-dev/cli":               "induction",
	"backbar-dev/monitor":           "monitor",
	"backbar-dev/monitor-collector": "monitor",
	"backbar-dev/examples":          "examples",
}

const sharedLoop = `Start with the user action and a way to observe success. Check the local
README and AGENTS.md. Keep one owner on the existing item through verified use.
Use the charter's decision tiers. Routine implementation belongs to the
agent. Keep required review scoped to the change. Cite the actual rule or
observed failure when blocked. Prefer removing the decision or using an
existing feature before adding checks, services or standing instructions.

After required pre-push checks, push your eligible branch. For routine
changes, open a ready PR and enable the configured automatic merge in the
same step. On GitHub run gh pr merge <number> --auto --squash. CI decides
when it lands. Skip routine review requests. Preserve explicit holds and
required reviews for changes covered by the charter.

A wait applies only to the work that depends on it. Record the dependency
and the event that clears it once. Keep independent work ready, even on
the same product. Before stopping, check each remaining goal for a task
you can complete now. Reuse valid evidence. Distinguish a merge, a
release, installation and successful use. Check one affected consumer.`

const learn = `

Record the user action, version and observed outcome in the existing item.
Run backbar guide engineering for the shared workflow and examples.`

const engineering = sharedLoop + `

Where a lesson belongs

A brand issue in both a Gas app and a Block site may belong in Label.
Try the same pack version and narrow viewport in each. If only one breaks,
check its rendering path first. Put the regression with the owner. Record
the upgrade step for existing projects as well as the fresh project result.

For an audience change, exercise an allowed and a denied visitor. Check
routes and data in Gas, pages and feeds in Block, and the applied rules
in Machine if installation changes the result. Use fictional records.

Before removing a check, identify what catches the same failure, the cost
today and when to restore it. Compare the next similar delivery for elapsed
time, retries, human intervention and missed defects. Record whether to keep
or reverse the change, or why the comparison remains inconclusive.`

const maintain = `

Use the component's own build and review instructions. Verify the change
in a consumer.` + learn

const gas = `Maintaining Gas, the Go app template
Reproduce the problem in a fictional app. Test the default in a fresh app
and the upgrade in an existing one. Keep app-specific choices in the app.
Check shared runtime behaviour in Circuit. Update the relevant recipe or
docs/DECISIONS.md when the developer's choice changes.
For work inside a generated app, run backbar guide app.` + maintain

const block = `Maintaining Block, the static site template
Use a small site fixture. Check the built pages, navigation and feeds for
each affected audience with make check. Try the change in a fresh site
and an existing site. Document any regeneration or server handoff.
For work inside a generated site, run backbar guide site.` + maintain

const label = `Maintaining Label and brand packs
Read CONTRACT.md and VENDOR.md where present. Run make check on the pack.
For a shared change, use the same version in Gas (make pack, make generate)
and Block (make brands, make check) where supported. Inspect the rendered
controls at narrow widths, with keyboard focus and zoom. Keep organisation
choices in the pack and shared validation in the contract.` + maintain

const circuit = `Maintaining Circuit, the shared application API
Start with a consumer that demonstrates the behaviour. Cover the changed
contract in Circuit and try the proposed version in that consumer. For a
migration, exercise an old record, a new write and the supported recovery
path with fictional data. Document any restore requirement.` + maintain

const machine = `Maintaining Machine, the server platform
Read the architecture and maintainer notes, including docs/charter.md and
docs/maintainers/parallel-agents.md where present. Test the affected server
integration in a disposable fixture. Explain upgrade and recovery steps.
For an installed server checkout, run backbar guide server.` + maintain

const interlock = `Maintaining Interlock
Trace one policy decision from input through the reported result. Use
fixtures for permitted, refused and missing inputs. Show which projects
are affected and what their maintainers need to change.` + maintain

const induction = `Maintaining Induction, the backbar CLI
Start with the command and its repository fixtures. Check human and JSON
output, existing schema compatibility and unsupported project types. Keep
the target repository's scripts authoritative. Run make ci before pushing.` + maintain

const monitor = `Maintaining Monitor and Monitor Collector
Trace one sample through collection, transport and display. Interrupt a
fictional stream and verify that stale data is visible, then show recovery.
Compare update delay, memory, CPU and traffic at the same client count.
For the Monitor app's normal checks, run backbar guide app.` + maintain

const examples = `Building examples and demos
Start with the visitor's task and fictional data. Show what worked locally,
in staging or live. Use backbar guide app or backbar guide site for the
underlying project. Route repeatable fixes to Gas, Block, Label, Circuit
or Machine and verify the example consumes the resulting version.` + learn
