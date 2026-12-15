#!/usr/bin/env bash
# Report local tools even when Go is missing. Never let go version fetch Go.
set -eu
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
report=${DOCTOR_REPORT:-doctor.json}
tmp=$(mktemp "$report.XXXXXX")
trap 'rm -f "$tmp"' EXIT
case "$(uname -s)" in
  Darwin) os=mac ;;
  Linux) os=linux ;;
  *) os=other ;;
esac
arch=$(uname -m | tr -cd 'A-Za-z0-9_-')
outcome=ok
separator=
printf '{"schema":"backbar.doctor/1","generated_at":"%s","os":"%s","arch":"%s","checks":[\n' \
  "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$os" "$arch" >"$tmp"

# Keep the Gas report format. Only fixed messages and versions enter the file.
record() {
  local id=$1 status=$2 problem=$3 found=$4 wanted=$5 fix=$6
  if [ "$status" = fail ]; then outcome=fail; fi
  printf '%-4s  %-10s %s\n' "$status" "$id" "${found:-missing}"
  if [ -n "$fix" ]; then printf '      %s\n' "$fix"; fi
  printf '%s{"id":"%s","required":true,"status":"%s","problem":"%s","found":"%s","wanted":"%s","fix":"%s"}\n' \
    "$separator" "$id" "$status" "$problem" "$found" "$wanted" "$fix" >>"$tmp"
  separator=,
}

wanted=$(awk '$1=="toolchain" && $2 ~ /^go[0-9]+[.][0-9]+[.][0-9]+$/ {print $2;exit}' go.mod)
pin=$(sed -nE 's/^go *= *"([0-9.]+)" *$/go\1/p' mise.toml | head -1)
if [ -n "$wanted" ] && [ "$pin" = "$wanted" ]; then
  record go_pins ok "" "$pin" "$wanted" ""
else
  record go_pins fail pins_disagree "$pin" "$wanted" "Set the same Go version in mise.toml and the toolchain line of go.mod."
fi
have=$(go version 2>/dev/null | awk '$3 ~ /^go[0-9]+[.][0-9]+[.][0-9]+$/ {print $3;exit}')
if [ -z "$have" ]; then
  record go fail missing "" "$wanted" "Run mise install, then mise exec -- make doctor."
elif [[ "$have" =~ ^go1\.([0-9]+)\. ]] && (( BASH_REMATCH[1] < 21 )); then
  record go fail too_old "$have" "$wanted" "Run mise install and mise exec -- make doctor to use $wanted."
elif [ "$have" != "$wanted" ]; then
  record go warn wrong_version "$have" "$wanted" "Run mise install and mise exec -- make ci to use $wanted."
else
  record go ok "" "$have" "$wanted" ""
fi
for tool in git gofmt shasum; do
  if command -v "$tool" >/dev/null; then
    record "$tool" ok "" present present ""
  else
    record "$tool" fail missing "" present "Install $tool before running make ci."
  fi
done
printf '],"outcome":"%s"}\n' "$outcome" >>"$tmp"
mv "$tmp" "$report"
echo "The report is in $report."
[ "$outcome" = ok ]
