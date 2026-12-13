# Developing Induction

Read the [Backbar engineering handbook](https://github.com/backbar-dev/engineering) and the [command guide](README.md#choose-your-guide). Run `backbar guide induction` and `backbar guide engineering` when available.

Keep guide selection separate from project detection and permissions. Test human and JSON output on fictional fixtures. Preserve output schema compatibility. Run `make ci` before pushing. Push a feature branch, open the pull request ready (not as a draft) and turn on auto-merge with `gh pr merge --auto --squash`. GitHub merges it when the required checks pass. Leave a pull request as a draft, or turn auto-merge off, to stop it. `make ci` does not include vulnerability discovery; CI runs `make vuln` on main daily, not on pull requests.
