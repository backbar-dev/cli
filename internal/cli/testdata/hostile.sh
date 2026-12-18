#!/bin/sh
# Configure a disposable repository for TestRepositoryQueries. A callback
# leaves a local marker. No real credentials, servers or signer are needed.
set -eu
hook="$(pwd -P)/.git/marker"
cat >"$hook" <<'EOF'
#!/bin/sh
printf 'called\n' >> "$QUERY_MARKER"
exit 1
EOF
chmod 700 "$hook"

case "$1" in
  fsmonitor) git config core.fsmonitor "$hook" ;;
  filter|filterproc)
    key=clean
    if [ "$1" = filterproc ]; then key=process; fi
    git config "filter.fixture.$key" "'$hook'"
    echo '*.md filter=fixture' >.gitattributes ;;
  ext)
    git config protocol.ext.allow always
    git remote add origin "ext::$hook" ;;
  sshcmd)
    git config core.sshCommand "'$hook'"
    git remote add origin ssh://x@example.invalid/repo ;;
  sshcmdgh)
    git config core.sshCommand "'$hook'"
    git remote add origin git@github.com:example/repo
    git config "url.ext::$hook.insteadOf" git@github.com: ;;
  insteadof|cred|askpass)
    git remote add origin https://github.com/example/repo
    case "$1" in
      insteadof)
        git config protocol.ext.allow always
        git config "url.ext::$hook %S .insteadOf" https://github.com/ ;;
      cred) git config credential.helper "!$hook" ;;
      askpass) git config core.askPass "$hook" ;;
    esac ;;
  uploadpack)
    git remote add origin "$(pwd -P)"
    git config remote.origin.uploadpack "'$hook'" ;;
  includeif)
    git config --file .git/included core.fsmonitor "$hook"
    git config --file .git/included filter.fixture.clean "'$hook'"
    git config "includeIf.gitdir:$(pwd -P)/.git.path" included
    echo '*.md filter=fixture' >.gitattributes ;;
  include)
    git config --file .git/included core.fsmonitor "$hook"
    git config --file .git/included gpg.program "$hook"
    git config include.path included ;;
  editor) git config core.editor "$hook"; git config sequence.editor "$hook" ;;
  textconv)
    git config diff.fixture.textconv "$hook"
    git config diff.fixture.command "$hook"
    echo '*.md diff=fixture' >.gitattributes ;;
  altrefs)
    git config core.alternateRefsCommand "$hook"
    mkdir -p .git/other/objects
    printf '%s\n' "$(pwd -P)/.git/other/objects" >.git/objects/info/alternates ;;
  protofile)
    git config protocol.file.allow always
    git remote add origin "file://$(pwd -P)"
    git config remote.origin.uploadpack "$hook" ;;
  hooks)
    mkdir -p .git/hooks
    git config core.hooksPath .git/hooks
    for h in post-index-change reference-transaction post-checkout; do
      cp "$hook" ".git/hooks/$h"
    done ;;
  gitfile)
    # Exercise a checkout whose Git directory is elsewhere.
    other="$(dirname "$QUERY_MARKER")/metadata"
    git config filter.fixture.clean "'$other/marker'"
    git config filter.fixture.required true
    git config core.pager "$other/marker"
    git config diff.external "$other/marker"
    git config core.fsmonitor "$other/marker"
    mv .git "$other"
    printf 'gitdir: %s\n' "$other" >.git
    echo '*.md filter=fixture' >.gitattributes ;;
  submod)
    src="$(dirname "$QUERY_MARKER")/src"
    git init -q "$src"
    git -C "$src" commit -q --allow-empty -m fixture
    git -c protocol.file.allow=always submodule -q add "$src" child
    git commit -qm child
    git -C child config core.fsmonitor "'$hook'"
    git -C child config core.hooksPath "$(pwd -P)/.git"
    touch child/new
    git config submodule.child.update "!$hook"
    git config status.submoduleSummary true
    git config diff.submodule log ;;
  envs)
    other="$(dirname "$QUERY_MARKER")/other"
    git clone -q --bare . "$other"
    git --git-dir="$other" config core.fsmonitor "$hook"
    git --git-dir="$other" config core.pager "$hook"
    for name in status rev-parse config ls-remote cat-file remote; do
      cp "$hook" "$other/git-$name"
    done ;;
  pager) git config core.pager "$hook"; git config pager.status true ;;
  diffext) git config diff.external "$hook" ;;
  gpgprog|replace)
    # A signature header on a throwaway commit must never select or run a verifier.
    git config gpg.program "$hook"
    git config gpg.ssh.program "$hook"
    git cat-file commit HEAD | awk '{print} /^committer / {
      print "gpgsig -----BEGIN PGP SIGNATURE-----"
      print " Zg=="
      print " -----END PGP SIGNATURE-----"
    }' >.git/fixture-commit
    id=$(git hash-object -t commit -w .git/fixture-commit)
    if [ "$1" = replace ]; then
      git replace HEAD "$id"
    else
      git update-ref HEAD "$id"
    fi ;;
  *) exit 2 ;;
esac
# Keep the size and change the timestamp so ordinary Git must read the file.
printf 'modified\n' >README.md
touch -t 202501010000 README.md
