#!/usr/bin/env bash
# CI gate: no tracked file names the GitHub org this repository left on 2026-12-19
# (hadron-memory, now amalitlab; hadron-cli#4130, amalitlab/hadron-internal#147),
# except where scripts/old-owner-allowlist.txt says why it must stay.
#
# A hit is a line that contains the old org followed by a slash, in any case: an
# owner/repo name, a github.com path, a module path or a Homebrew tap. A header or
# a word that only shares the prefix (x-<old>-keys) is not one. Every tracked text
# file of the work tree is read; binary and untracked files are not.
#
# The allowlist has one entry per line: `<path glob>|<fixed text>`. A hit is
# allowed when its path matches the glob (bash pattern, `*` crosses `/`) and the
# line contains the fixed text; an empty fixed text allows every line of the file.
# Blank lines and lines starting with `#` are ignored. Each entry carries its reason
# in the comment above it. The allowlist itself is never judged.
#
# usage: check-old-owner.sh   (from anywhere inside the work tree)
# Exit 0: no hit outside the allowlist.
# Exit 1: at least one, each printed as path:line:text.
# Exit 2: the gate could not judge (not a git work tree, git grep failed, no
#         allowlist, a malformed entry). It never passes by default.
set -euo pipefail
export LC_ALL=C

root=$(git rev-parse --show-toplevel 2>/dev/null) || {
  echo "check-old-owner: not inside a git work tree, so nothing was judged" >&2
  exit 2
}
cd "$root"

# The name is composed so this file holds no hit of its own.
old="hadron""-memory/"
allowlist=scripts/old-owner-allowlist.txt
if [[ ! -f $allowlist ]]; then
  echo "check-old-owner: $allowlist is missing, so nothing was judged" >&2
  exit 2
fi

globs=()
texts=()
n=0
while IFS= read -r entry || [[ -n $entry ]]; do
  n=$((n + 1))
  entry=${entry%$'\r'}
  [[ -z $entry || $entry == \#* ]] && continue
  if [[ $entry != *"|"* || -z ${entry%%|*} ]]; then
    echo "check-old-owner: $allowlist:$n is not '<path glob>|<fixed text>', so nothing was judged" >&2
    exit 2
  fi
  globs+=("${entry%%|*}")
  texts+=("${entry#*|}")
done <"$allowlist"

rc=0
hits=$(git -c core.quotePath=false grep --no-color --no-textconv -I -n -i -F -e "$old" -- .) || rc=$?

# git grep exits 0 (found), 1 (nothing found) and anything else on an error.
case $rc in
  0 | 1) ;;
  *)
    echo "check-old-owner: git grep failed (status $rc), so nothing was judged" >&2
    exit 2
    ;;
esac

# Case-insensitive text match (GitHub owner names are); bash 3.2 (macOS) has no ${x,,}.
shopt -s nocasematch
bad=()
if [[ $rc -eq 0 ]]; then
  while IFS= read -r hit; do
    path=${hit%%:*}
    rest=${hit#*:}
    text=${rest#*:}
    # The allowlist names the text it allows.
    [[ $path == "$allowlist" ]] && continue
    allowed=0
    for i in "${!globs[@]}"; do
      # shellcheck disable=SC2053 # the glob is a pattern on purpose
      if [[ $path == ${globs[$i]} ]] && [[ -z ${texts[$i]} || $text == *"${texts[$i]}"* ]]; then
        allowed=1
        break
      fi
    done
    [[ $allowed -eq 1 ]] || bad+=("$hit")
  done <<<"$hits"
fi

if [[ ${#bad[@]} -eq 0 ]]; then
  echo "check-old-owner: no old org name outside $allowlist."
  exit 0
fi

# The text is file content a pull request controls: dropping CR keeps each finding on
# its own line, which starts with the path.
printf '%s\n' "${bad[@]}" | tr -d '\r' >&2
echo "check-old-owner: the line(s) above name the old GitHub org; the org is amalitlab since 2026-12-19 (hadron-cli#4130)." >&2
echo "Use amalitlab, or, where the old name must stay, add an entry with its reason to $allowlist." >&2
exit 1
