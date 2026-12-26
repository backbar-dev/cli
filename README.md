# backbar, the Induction CLI

backbar is the command line for Backbar's servers, apps and static sites. It is
written first for coding agents. It wraps the scripts each repository already
carries, so those scripts remain the source of truth, and it gives them one
stable interface with structured output.

Start with the [Backbar engineering handbook](https://github.com/backbar-dev/engineering) for the shared workflow.

## Start with a task

If you have an idea for an app, you can start by giving Claude this prompt.

> Read the README and AGENTS.md at https://github.com/backbar-dev/gas.
> Our club hires out a room. Ask me what should happen when two groups
> want it at the same time. Help me create my own copy and show me a local
> example. I want to save both requests and reopen them. Use fictional
> data and keep the example on my computer.

Replace the club example with one decision you make in your own work.
For a handbook or other site, start with https://github.com/backbar-dev/block.
To set up a new server from macOS or Linux, follow Theatre’s step-by-step guide at
https://github.com/backbar-dev/theatre/blob/main/SETTING-UP.md.
For a running server, open its repository and run `backbar guide server`.

With Induction installed, run `backbar guide empty` anywhere to compare
the three templates. In an empty folder, `backbar init` presents the same
choices and returns exit 3 for the owner's decision. Both commands expose
`result.starters` with `--json`. Neither creates files or contacts GitHub.

### From a local example to a working app

You can give Claude these prompts one at a time. The example continues
the room hire request above. Use your own rules for who gets the room.

**Try a difficult case on your computer**

> One group leaves at 11 am. Another wants to start at 11.30 and needs
> 45 minutes to set up. Show me when their use of the room overlaps.
> Ask me how we should handle it before changing either booking.
> Restart the app and show me both requests again.

The second group needs the room from 10.45 am. If your rule includes
setup time, you should see a 15-minute clash. Check the saved times
yourself. This is a useful example to repeat after every update.

**Prepare to share the app**

> Read the app’s deployment guide. Build the container locally and show
> me where my records will live when the container is replaced. Explain
> what needs to be published, who will operate the server and what they
> need from me. Stop before publishing anything.

For Backbar, the app owner and server operator agree on the address and
roles. After the approved build is published, the app creator gives the
operator the reviewed `backbar.yaml` and image reference pinned by digest. On another
container host, ask the operator to review `docs/STANDALONE.md` in the
generated app and identify who manages sign-in, storage and backups.

**Check the live app and plan the next change**

> Once the operator has deployed the approved version, confirm which
> version is running. Repeat the clash example with approved test records.
> Before the next update, show me how to return to this version and what
> would happen to bookings made after the update.

Ask the assistant to use `backbar guide app` for the commands. A local
build alone cannot tell you which version the server is running.

## Getting started

With Git 2.36 or later and Go installed, build from source and try the
read-only guide.

```sh
git clone https://github.com/backbar-dev/cli.git
cd cli
make build
./bin/backbar guide engineering
./bin/backbar guide --dir /path/to/your/checkout
```

For use across projects in the same terminal, run `export PATH="$PWD/bin:$PATH"` from the CLI checkout.
The handbook and guide work independently. The guide reads local repository
metadata and needs no account, remote service or running server.

## Building

Run `make doctor` before building. This checks the local Go version, Git,
gofmt and shasum without downloading tools. It writes `doctor.json` in the
checkout. If Go is missing or differs from the version in `go.mod`, install
the pinned toolchain with mise or use your own matching Go installation.

```sh
mise install
mise exec -- make doctor
mise exec -- make ci
```

backbar is a single static Go binary. Build it with `make build`, which writes
`bin/backbar`. `make dist` builds the release binaries for macOS and Linux and
writes their checksums to `dist/SHA256SUMS`.

The build is reproducible: two builds of the same commit with the same Go
toolchain are byte-identical, and `make reproducible` checks that.

## Prepare a release

The release owner chooses a version and a clean commit on main with passing
checks. Check the separate vulnerability workflow before publishing. An
unresolved finding holds the release. From that checkout, run the following
with the chosen version in place of the example.

```sh
mise exec -- bash scripts/prepare-release.sh v1.2.3
```

The script uses the pinned Go toolchain and creates a fresh directory under
`dist/`. It checks the four binaries against `SHA256SUMS` and verifies the
embedded version when the build host matches a target. It prints the source
commit and output directory. It creates no tag and uploads nothing.

The release owner publishes a GitHub release in `backbar-dev/cli` with the
same tag and exact commit, attaching the four binaries and `SHA256SUMS`
from that directory. Include changes to commands and JSON schemas in the
notes. Download all five files into a fresh directory and run
`shasum -a 256 -c SHA256SUMS`. On a matching platform, make the downloaded
binary executable and run its `version` command to confirm the published
version and platform.

## Commands

| Command | What it does |
|---|---|
| `backbar guide [topic]` | Prints orientation for the repository it is run in. The security topic sets out the safety rules. |
| `backbar find WORDS...` | Searches the local feature register for existing work. |
| `backbar context` | Shows the project type, its name, the target server and what backbar believes this checkout can do. |
| `backbar doctor` | Checks the tools on this machine and the commit signing settings. In a server repo, it also checks that the server answers through its admin alias. |
| `backbar init` | Works out the kind of repository and hands over to its own setup script. |
| `backbar declare --image IMAGE` | Prints a draft `backbar.yaml` for a third-party image already on this computer. |
| `backbar lint` | Checks the app’s `backbar.yaml` against the draft schema and local references. Runs offline without Git, Go or a Makefile. |
| `backbar check` | Runs the checks in a Gas app or Block site. In a server repository it checks files, inventory, Caddy routes and declared copies. For another app, use `backbar lint` for its declaration and follow the author's test instructions. |
| `backbar status` | Shows local state. In a server repo, it also shows the selected release, the last recorded deployment, the result of `auto-deploy.service` and the last conformance check. With passwordless administrator access, it can show the recorded deploy attempt, containers, Backbar requests and grants, and backup-job freshness. For a deploy resumed at boot, see “Knowing a deploy has finished” in `scaffold/docs/16-working-on-a-server.md`. |
| `backbar deploy wait` | Waits for a recorded server deployment, a matching `X-Release` header or both. |
| `backbar repo health` | Reports merge times, workflow failures and pull requests needing attention. |
| `backbar schema commands` | Prints the command catalogue, with every flag, output schema version, error code and exit code. |

Every command takes `--json` and `--dir`. Run `backbar <command> --help` for a
command's flags.

## Start with an existing image

Use the app author’s `backbar.yaml` if they supply one. Otherwise, start
with `backbar declare --help`. You can do this in an empty directory.

If the app is already running, keep its volumes and backup settings.
`backbar declare` reads the image metadata. It cannot tell which volume
holds the existing records.

Before switching, ask the operator to
[render the copy](https://github.com/backbar-dev/machine/blob/main/docs/04-server-repo.md#an-app-declared-in-backbaryaml)
and compare each data mount with `source` and `target` in the generated
`docker-compose.yml`. A new volume can replace the old one at `/app/data`.
For files and SQLite, check that `BACKUP_PATHS` in `backup.plan` names
the data volume with the `deploy_` prefix. If the volume changes, the
operator must verify the data move and the last save before switching.

For a new installation, check the app’s instructions for every folder it
writes to. Docker may list only some of them. For example, suppose a notes
app exposes one HTTP port, stores `/app/data/notes.db` and writes temporary
files under `/tmp`. Give `--sqlite` the folder containing the database.

```sh
backbar declare --image notes:1 --sqlite /app/data --temp /tmp
```

Use a local Docker context with a Unix socket and an image you already
have. The command reads image metadata without pulling or starting the
image. Give `--port` if it exposes several ports or none. If its check
calls curl or wget directly, confirm the replacement with `--health-path`.

Review the data class, routes, startup command and health check. The
[Uptime Kuma example](https://github.com/backbar-dev/machine/blob/main/spec/backbar-yaml/v1/examples/valid/kuma.backbar.yaml)
shows how to override the startup command and health check.

For the notes app, look under `storage` for
`/app/data` with `kind: data` and `backup: sqlite`. Use `--files` for other
folders to back up and `--cache` for a cache to keep without a backup.
Temporary folders start empty.

Save the reviewed draft as `backbar.yaml` and run `backbar lint`. Lint
checks the file and cannot discover missing folders. With `--json`, the draft
is in `result.yaml`. The server operator approves access separately.

## Check an app declaration offline

Run `backbar lint` in the directory containing `backbar.yaml`. From the
parent directory, run `backbar lint --dir ./my-app`. Both commands read
only the app’s `backbar.yaml`. You can call `backbar lint` from `make ci`
without starting the build again.

A pass means the file matches the draft schema and its local references
agree. The server still needs to check its grants and the actual workloads.
A path alone cannot tell you whether a directory exists or which database
a service runs.

Suppose `POST /notes` and `POST /notes/**` both require the declared
`volunteer` role. Typing `who: steward` on the first route can produce
several errors about an unknown role and conflicting routes. Correct
the typo to `who: volunteer` and run `backbar lint` again. The route
errors clear without adding a role.

For automation use `backbar lint --json`. Look for `result.draft` and
`result.passed`. Exit 0 means the offline checks passed. Exit 1 means the
file is missing, unreadable or invalid. Fix the reported problem and rerun.

## Check repository health

Run `backbar repo health` in a checkout, or specify `--repo OWNER/NAME`.
For an organisation, try `backbar repo health --org acme --window 168h --json`.
The command uses your signed-in GitHub CLI to read visible repositories,
pull requests and Actions. It makes no changes.

The window defaults to 48 hours and covers merges only. Median time runs
from opening to merging. Ignore the zero median when the merge count is zero.
For each active workflow the report follows consecutive failed completed
runs on main back to the first failure. It lists open pull requests with
successful checks and no auto-merge, drafts opened over two days ago and
titles or descriptions containing `[skip ci]`. A green draft can appear
in both lists. Check intentional holds before acting on a result.

## Choose your guide

Run `backbar guide` in your checkout. Use `backbar guide engineering` anywhere
for the shared delivery loop, how to pass a fix between projects and how to
evaluate removing a check. All topics ship in the binary and work offline.

| Task | Explicit topic after `backbar guide` |
| --- | --- |
| Build a Gas app or Block site | `app` or `site` |
| Maintain a template | `gas` or `block` |
| Assemble a task screen or work on a brand pack | `label` |
| Maintain the platform or CLI | `machine`, `circuit`, `interlock` or `induction` |
| Work on monitoring or demos | `monitor` or `examples` |
| Operate a server or read the safety rules | `server` or `security` |
| Start a project or explore topics | `empty` or `overview` |

The default guide recognises known GitHub origins from local Git configuration.
Other checkouts use the guide for their template. An app with a valid
`backbar.yaml` and no recognised template gets `overview` with instructions
for checking the declaration and handing the image to the operator.
Run `backbar guide overview` for the general introduction. On a fork or
when working in another role, name the topic explicitly. In Monitor use
`backbar guide app` for normal app checks. In JSON, `topic` selects the
reading material and `project_type` still describes the checkout. Guide
selection never changes what commands can do.

### Refresh the offline guides

The [engineering handbook](https://github.com/backbar-dev/engineering#component-guides)
owns the component table, shared workflow and worked examples. Edit the
handbook first. To update Induction from a local handbook checkout, use
a reviewed revision and inspect the generated diff.

```sh
revision=$(git -C ../engineering rev-parse HEAD)
python3 -B scripts/sync-guides.py ../engineering "$revision"
python3 -B scripts/sync-guides.py ../engineering "$revision" --check
git diff -- internal/cli/handbook_generated.go
```

The snapshot records the commit and SHA-256 of the source documents.
The script reads Git objects, so uncommitted edits stay out of the build.
To check an existing snapshot use the commit in its header. Building or
running the CLI requires neither Python nor a handbook checkout.

## Feature search

Before adding a feature, ask your agent to search the repository’s register.
In a Label checkout, for example, `backbar find dashboard` shows the
shared dashboard presentation and points to its source. Implementation,
verification and deployment are separate facts.

The command uses Circuit’s `kitregister` on PATH. To install the tested version,
run `go install github.com/backbar-dev/circuit/cmd/kitregister@v0.34.0`
and put the Go binary directory on PATH. The search itself works offline.

```sh
backbar find --dir /path/to/label --limit 3 --json dashboard
```

For a capability, `status.first_release` gives the first release that
included it. `status.latest_change` gives the first release that included
its latest change. Both come from local Git history. A shallow checkout
can show `unknown`. A template without a matching tag can show `unreleased`
even when you can use its code. Check `status.deployed` separately.

Read `result.matches` in relevance order. An empty list is a successful
search (exit 0). Check the code too. Exit 2 means missing search words,
an invalid limit or a checkout without `capabilities.yaml`. Exit 5 means
the tool is missing or could not return complete results.

## Find the local development commands

Ask your agent to run `backbar context --json` in an app or site checkout.
Read `result.local_commands` in order. Each entry gives a purpose and an
argument array to run from `result.repo.root`. For example, a Gas app can
offer `make doctor`, `make run`, `make ci` and `make image`. Without `ci`,
each available check appears separately in the order `backbar check` runs
it (`test`, `lint`, `check-generated`). The optional `image` step builds a
local container image. Publishing is a separate step. A Block site can offer
`make doctor`, `make serve` and `make check`. Run checks in a separate
terminal while the preview is running.

Context reads the Makefile without running it. It reports only recognised
targets in a template it knows. An app with a valid `backbar.yaml` can have
`project_type` set to `app` and `repo.kind` set to `unknown`. For example,
a Python app can have a valid declaration and no recognised Make targets.
Run [`backbar lint`](#check-an-app-declaration-offline) in the directory
containing `backbar.yaml`. Use the app’s own guide to build and test it.

For this Python app, `publish_image` and `request_deployment` stay false.
The declaration alone cannot tell the CLI how the app is published.
Once the approved build is in the registry, check that it came from the
reviewed source commit. Give the operator `backbar.yaml` from that commit
and the full registry reference ending in `@sha256:…`. A local image ID
cannot identify the published build. The operator then
[checks the server’s decisions](https://github.com/backbar-dev/machine/blob/main/docs/04-server-repo.md#an-app-declared-in-backbaryaml).

## Read the server setup checklist

In a server checkout, run `backbar init --checklist --json` to see every
step from Machine’s `setup.sh --json`. Use `--plan` to preview the call
without running the script. Omit the outer `--json` for a readable list.
This option takes no script arguments and never runs suggested commands.

On exit 3, match `result.checklist.next` to an ID in
`result.checklist.steps`. Read the missing items and the linked instructions.
If the next step is marked `blocked-on-human`, the CLI returns
`INIT_PENDING` and explains why the owner is needed. For `todo`, it returns
`INIT_TODO`. The checklist grants no additional permissions.

Exit 0 means the checklist is complete, or that a preview succeeded.
Provisioning stays with the owner. Exit 1 means setup failed or the
scaffold did not return a consistent schema 1 checklist. Use plain
`backbar init` for older scaffolds. Exit 2 means incorrect arguments
or a checkout of the wrong kind.

## Preview setup

Run `backbar init --plan --json` from a checkout to see which setup script
would run. For a new app or site, use the questions in `result.next` to
collect the owner's choices. Check the local script for supported flags
and defaults. The CLI supplies `--yes`, so setup will not pause to ask
for missing information. Put your answers after `--` and preview again.

This partial example shows how to pass a title containing spaces.

```sh
backbar init --plan --json -- --name rota --title "Club rota"
```

Read `result.repo.root` and `result.step.command` as the working directory
and argument list. A preview leaves `action` at `none` and marks the step
`skipped`. A preview exits 0 when it finds a handoff or the manifest already
has a project name. Exit 1 means the setup script is missing or failed,
2 means incorrect use or an unknown project, and 3 means an empty
directory needs a template choice.

For apps and sites, `repo.initialised` means the original template marker
is gone. A site can keep the name `example-site` after setup. The script
can replace the marker before its tests fail. On `INIT_FAILED`, read
`result.step.output_tail` and `result.next`. Once the marker is gone, another
`init` in the same copy exits 0 without running the script.
Keep your changes. If Gas stopped at its final tests, fix the cause and
run `make test` in the same copy. This repeats the setup checks. Use
`backbar check` for the full project checks. For a site that stopped at
`make check`, fix the cause and run `bash scripts/init.sh` from the site root.

A preview does not run the script,
validate its inputs or check server readiness. Arguments are visible in the
output. Omit `--plan` to perform setup once the choices are confirmed.

## Working with an agent

The JSON output of every command is an envelope with `schema_version`,
`command`, `ok`, `result` and `error`. `backbar schema output <command>` lists
a command's fields and their types. Within a schema version, fields are only
ever added; a test fails if a promised field disappears or changes type.

An error carries a `code` and three flags. If `retryable` is true, the same
command may succeed later. If `agent_can_remediate` is true, the agent can fix
the cause itself. If `human_approval_required` is true, the agent stops and
asks the owner. The exit code follows from the error code, and the catalogue
lists both.

backbar never prompts. Each script it runs has its standard input on
`/dev/null`, and `init` always passes `--yes` to a template's setup script. No
command has a `--force`, and a refusal stands until its cause has been fixed.

The capabilities `backbar context` reports are advisory. backbar is never the
enforcement boundary. That boundary is the owner's signing key, the server's
signature check and the server's own access rules.

## Safety

backbar holds no credentials and never signs a commit. It uses the git, ssh
and gh sign-ins already set up on the machine, and it runs ssh in batch mode,
so ssh fails rather than asks for a passphrase.

Everything backbar sends to a server is one of three fixed read-only scripts
in `internal/remote`. They use non-interactive `sudo -n` for literal file
reads and status reads. If sudo requires a password, the script
skips the administrator reads. The status
script reads the version manifest, decision report, freshness record and
attempt summary when available. It matches the manifest and decisions to the
same selected release and capture time. If complete captures disagree, it
reads once more within the same timeout. The decisions show requested image
digests and grants. The manifest shows observed container digests and states.
Backup freshness describes the time of the scheduled check. In JSON,
`within_limit_at_check` and `overdue_at_check` refer to `checked_at`.
Before the first job record, the latest individual service stamp can supply an
estimate. The last success of the whole job stays unknown in that case. Each report
has a 1 MiB limit after line breaks are removed. Missing, oversized or
stale release data leaves the corresponding observation unavailable.
The CLI rejects an entire status reply over 8 MiB, including diagnostics.
Decision values can contain up to 16 nested objects or lists. Without
runtime observations, approval remains unknown. The `journal_status` field
distinguishes a recorded attempt, an empty journal, a missing program,
an unsupported summary command and an unavailable observation.

backbar never edits a `.env` file on a server and never puts a secret on a
command line. An app's settings are changed with the server repo's
`scripts/set-app-secret.sh`.

In restricted mode, backbar reads through the server's admin alias, which it
takes from the inventory's host name with `-admin` added. If that alias is not
configured, backbar stops and says so. It never tries another name.

## How the commands decide

`deploy wait` in a server repo waits for the auto-deploy unit to finish
and for both `/opt/deploy` and the server's `last-deployed` record to name
the target commit. The link can move while the old app still answers.
A recorded deployment can still be waiting for DNS or a certificate.
A pre-deploy check can also leave one app on its previous image. Run
`backbar status` and match the reported update to your commit. Check for
held apps and services. If the latest entry is a plan or a different
update, ask the operator for the matching deployment record.

Without `--url` the CLI does not check HTTP.
In `status --json`, `live_commit` names the selected release and
`last_deployed` names the last recorded deployment. If the server account
cannot read that record, verify the app from its own repo.
In an app repo, it waits until `--url` answers with an `X-Release` header that
names HEAD, or `--release`. In a server repo, `--url` with `--release` adds the
same check. Release names must match exactly. For Git commit IDs, either
side can be abbreviated. The CLI treats values of 7 to 64 hexadecimal
characters as commit IDs.

The first check runs immediately. By default the CLI pauses 15 seconds
between checks, or a quarter of the timeout if that is shorter. Set
`--interval` to choose a different pause. A positive `--timeout` includes
time spent waiting for the server and the page to answer. It starts after
the CLI identifies the target. `--timeout 0` runs one check without retrying.

A matching release can still return HTTP 503. Choose a public page that the
app serves with `X-Release`. For the Gas starter, use the home page.
Run `backbar deploy wait --require-2xx --url https://rota.example.com/`
to require a matching release and HTTP 200–299 in the same response.
This checks that page. Use `/readyz` only if the app exposes it at that address.
In JSON, `result.serving` reports whether the checks in `result.methods` passed.
With `--require-2xx` these include `http_2xx`. The last HTTP status is in
`result.http.status_code`. A matching release that stays unavailable exits 4
(`DEPLOY_TIMEOUT`). Without the flag only the release header matters for HTTP.

If the only replies are HTTP 408, 429 or 5xx without `X-Release`, the
check exits 4. The same applies if the page never answers. Wait a moment
and repeat the check. If the problem continues, run `backbar status` in the
server repository and check for held apps.

The CLI does not follow redirects or use your browser session. If every
page needs sign-in, keep that access rule. Open the app in your browser
and sign in. In the Network panel, reload the page and compare the
successful page response’s `X-Release` with the expected release. A
redirect to sign-in cannot confirm which version serves the page.

`status` reads the tip of a direct GitHub origin over HTTPS or SSH with
`git ls-remote` in a separate directory. With `--offline`, an unsupported
origin or an unsuccessful lookup, it uses the local origin ref if available.
`--local` leaves the server out. The changed-file count uses the checkout's
index, `.git/info/exclude` and executable bit settings. It skips custom
`core.excludesFile` paths and checkout filters. The count includes staged
submodule pointers. Check for changes inside a submodule from that
repository. The command stops if it cannot identify a Git working tree
or count its changes.
When `deploy wait` uses a cached local origin ref, confirmation applies only
to the displayed commit. Refresh the ref to check a newer push. If the
selected release and last recorded deployment differ at timeout, the CLI
shows both. Run `backbar status` in the server repository for the deployment
record. In an app checkout, `status` only checks the checkout and its origin.

The signature
field reports `N` for an unsigned commit and `E` for a signature the CLI has not verified.
The server checks release signatures.

For the latest journal entry, status uses
`sudo -n /usr/local/sbin/vps-deployd status --summary`. A plan can be the
latest entry even after a failed update. On older releases an app held at
precheck can have a recorded exit of zero. See `plan_only` and `held` in
the JSON attempt alongside the recorded exit.

`check` in a server repo runs the scaffold's own copies of
`check-server-files.sh`, `check-inventory.sh` and `check-generated-sync.sh`,
as the shared CI does. A check the pinned scaffold does not have yet is
reported as skipped. If every script is missing, the command exits 1 with
`CHECKS_FAILED` and `passed: false`.

## Testing

`make ci` runs gofmt, go vet, staticcheck, the tests and the reproducibility
check. Run `make ci` locally before pushing. The separate vulnerability
check runs daily on main and on demand.

The integration tests build fixture repositories in a temporary directory and
use a fake ssh in `internal/cli/testdata`, which answers from fixture files
and logs every call. No test touches a real server or the network.
