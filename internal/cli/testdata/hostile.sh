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
  uploadpack)
    git remote add origin "$(pwd -P)"
    git config remote.origin.uploadpack "'$hook'" ;;
  includeif)
    git config --file .git/included core.fsmonitor "$hook"
    git config --file .git/included filter.fixture.clean "'$hook'"
    git config "includeIf.gitdir:$(pwd -P)/.git.path" included
    echo '*.md filter=fixture' >.gitattributes ;;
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
