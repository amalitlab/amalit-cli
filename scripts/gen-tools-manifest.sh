#!/usr/bin/env bash
# Generate the manifest of registered hadron_* and amalit_* tool names from a
# hadron-server checkout (the server renames them one at a time, cli#4250) — the UNION of the two registries a product spec may legitimately
# cite:
#   1. MCP tools:    server.tool('<tool>', …) in EVERY non-test module under
#                    src/mcp/ — server.ts and the split modules it delegates to
#                    (agentDefinitionTools.ts, signingTools.ts, …). A tool
#                    registered behind a feature gate is still registered.
#                    MINUS the tools hadron-server DISABLES (see below).
#   2. Runner tools: RunToolDef { name: '<tool>' } in src/lib/runner/tools/*.ts
#
# Both server layouts are read (hadron-server#6153 moved src/ into per-module
# folders, keeping the rest of each path): the two directories above on a tree
# from before the move, and after it the same two under src/composition, each
# src/modules/<name> and each src/tools/<name>. The module directories are found
# by pattern, so a module that gains tools needs no change here. A directory
# that is not there is skipped; the union over those that are is the registry.
#
# The disabled-tool switch (hadron-server#3082, plan D1a, cli#1511): a disabled
# agent-team tool is registered through the helper DISABLE_HELPER, never
# server.tool(), so the SDK never lists it. The generator keys on that helper BY
# NAME and subtracts the disabled names from the MCP registry (only), so a
# disabled tool is skipped because it is disabled, not because its call text
# happens not to match the grep. The runner registry is unioned AFTER the
# subtraction: a runner tool that shares a disabled MCP name (hadron_task_create)
# stays. Two shapes of the helper are read, lexically and exhaustively:
#   (const|let) <alias> = <HELPER>(…)      then   <alias>(  '<tool>', …
#   <HELPER>(…)(  '<tool>', …                       (the direct form)
# Supported source layout. For server.tool( the quoted name is the first
# argument, on the opener line or the next line with code on it; comments are
# skipped, and an opener inside a comment or a string is not one (cli#4291). The
# extractor reads enough TypeScript to tell comments, strings, templates and
# regex literals apart, not all of it, and fails on a file that ends inside a
# comment or a template string. The disabled-helper reader is simpler:
# one opener per line, with the name on that line or the next. A name built by an
# expression is read by neither. Scripts cannot detect every miss, so the
# cross-check is the printed disabled set (GEN_TOOLS_PRINT_DISABLED=1)
# against internal/shippedtext/testdata/disabled_mcp_tools.txt at the deployed SHA.
# The generator refuses (exit 2) when the helper is not found or disables
# nothing: a quiet empty disabled set would silently re-list every disabled tool.
# Prints one tool name per line, sorted and de-duplicated, to stdout. The
# Makefile `tools-manifest` target writes this to internal/cmd/spec/mcp-tools.txt
# (embedded into `amalit spec check-tools`); `tools-manifest-check` diffs it for
# drift.
set -euo pipefail

# The server's disabled-tool helper (hadron-server src/mcp/disabledTools.ts,
# src/composition/mcp/disabledTools.ts since hadron-server#6153; #3082). A
# constant, not an env var: the manifest must be reproducible.
DISABLE_HELPER="offTeamTool"

DIR="${HADRON_SERVER_DIR:-../hadron-server}"

# server.ts is in src/mcp before hadron-server#6153 and in src/composition/mcp
# after it. A tree with neither is not a server checkout the generator can read.
if [ ! -f "$DIR/src/mcp/server.ts" ] && [ ! -f "$DIR/src/composition/mcp/server.ts" ]; then
  echo "gen-tools-manifest: neither $DIR/src/mcp/server.ts nor $DIR/src/composition/mcp/server.ts found — set HADRON_SERVER_DIR to a hadron-server checkout" >&2
  exit 2
fi

# The directories of each registry that exist in this checkout. $DIR is quoted,
# so only the module segment is a pattern; one that matches nothing stays as
# written and fails the -d test.
mcp=()
for d in "$DIR"/src/mcp "$DIR"/src/composition/mcp "$DIR"/src/modules/*/mcp "$DIR"/src/tools/*/mcp; do
  if [ -d "$d" ]; then mcp+=("$d"); fi
done
runner=()
for d in "$DIR"/src/lib/runner/tools "$DIR"/src/composition/lib/runner/tools "$DIR"/src/modules/*/lib/runner/tools "$DIR"/src/tools/*/lib/runner/tools; do
  if [ -d "$d" ]; then runner+=("$d"); fi
done

# disabled_in_file prints the tool names a module registers through the
# disabled-tool helper: the first quoted tool name at or after each call
# opener (same line, else the next line — the opener rule server.tool( uses,
# but each opener takes at most ONE name, so a kept tool on the next line is
# never read as disabled). The alias must start at a non-identifier character,
# and not after a '.', so turnoff( and x.off( are not the alias.
disabled_in_file() {
  local f="$1" aliases alt re
  aliases=$(grep -oE "(const|let)[[:space:]]+[A-Za-z_][A-Za-z0-9_]*[[:space:]]*=[[:space:]]*${DISABLE_HELPER}\(" "$f" \
    | sed -E 's/^(const|let)[[:space:]]+([A-Za-z0-9_]+).*/\2/' | LC_ALL=C sort -u | paste -sd'|' - || :)
  re="${DISABLE_HELPER}\\([^()]*\\)\\("
  if [ -n "$aliases" ]; then
    re="${re}|(^|[^A-Za-z0-9_.])(${aliases})\\("
  fi
  # The regex travels in the environment: awk -v would process its backslash
  # escapes (gawk turns \( into a bare paren and fails to compile it).
  RE="$re" awk '
    function firstname(str,   m) {
      if (match(str, /["\047](hadron|amalit)_[a-z0-9_]+["\047]/)) {
        m = substr(str, RSTART + 1, RLENGTH - 2); return m
      }
      return ""
    }
    {
      line = $0
      if (pending) {
        n = firstname(line); if (n != "") print n
        pending = 0
      }
      if (match(line, ENVIRON["RE"])) {
        rest = substr(line, RSTART + RLENGTH)
        n = firstname(rest)
        if (n != "") print n; else pending = 1
      }
    }
  ' "$f"
}

# The disabled set across every non-test MCP module. Aliases are per module.
disabled_set() {
  local f
  while IFS= read -r -d '' f; do
    disabled_in_file "$f"
  done < <(find "${mcp[@]}" -type f -name '*.ts' ! -name '*.test.ts' -print0) | LC_ALL=C sort -u
}

disabled="$(disabled_set)"
if [ -z "$disabled" ]; then
  echo "gen-tools-manifest: no tool is registered through ${DISABLE_HELPER} under ${mcp[*]} — the disabled-tool switch (hadron-server#3082) was not found or disables nothing. Refusing to print a manifest that would list disabled tools as live; update DISABLE_HELPER if the server renamed it" >&2
  exit 2
fi
if [ -n "${GEN_TOOLS_PRINT_DISABLED:-}" ]; then
  printf '%s\n' "$disabled" >&2
fi

# Fixed header — kept in the generator (not the Makefile) so the committed file
# is byte-for-byte reproducible and `make tools-manifest-check` can diff it.
cat <<'HEADER'
# Registered hadron_* / amalit_* tool names — the union of hadron-server's two tool
# registries (MCP server.tool() across src/mcp/ + runner RunToolDef), minus the MCP
# tools the server disables through its offTeamTool switch (hadron-server#3082;
# cli#1511). GENERATED, do not edit
# by hand: run 'make tools-manifest'. Embedded into 'amalit spec check-tools',
# which flags any such token in a spec that is neither in this list nor in
# mcp-tools-ignore.txt (a name under one prefix counts under the other).
# CI's tools-manifest-check fails if this drifts from
# hadron-server (the drift that let h-* shorthand rot silently — issue #240).
#
HEADER

# Byte collation is part of the generated artifact, independent of caller locale.
{
  # MCP tools: the name is the first argument to server.tool( (cli#4266); the
  # source layout read is described at the top. Every non-test module under the
  # MCP directories is read, nested ones included, because registration is split
  # across modules (hadron-cli#901). Test files register fixtures, not tools.
  # A failing pipeline fails the generator; an empty result is caught downstream
  # by the embed-sanity test and the drift diff.
  find "${mcp[@]}" -type f -name '*.ts' ! -name '*.test.ts' -print0 \
    | xargs -0 awk '
      # Splits a line into code (the line without its comments) and mask (code
      # with the inside of every string blanked, so that an opener is only found
      # in code). A block comment, a template string and a string that ends in a
      # backslash carry over to the next line. A regex literal is blanked like a
      # string. The code inside ${} is read as code: depth counts the open ones,
      # and braces[] the braces still open in each, so that the right } returns
      # to the template. control[] notes which open ( follows if, while or for,
      # after whose ) a regex can start.
      function scan(line,   i, n, c, two, len, cont) {
        code = ""; mask = ""; cont = 0
        n = length(line)
        for (i = 1; i <= n; i++) {
          c = substr(line, i, 1)
          two = substr(line, i, 2)
          if (block) {
            if (two == "*/") { block = 0; i++ }
          } else if (c == "\\") {
            code = code two
            mask = mask (length(two) == 2 ? "__" : "_")
            if (length(two) == 1 && quote != "") cont = 1
            i++
          } else if (quote == "`" && two == "${") {
            braces[++depth] = 0
            quote = ""
            code = code two; mask = mask two
            i++
          } else if (quote != "") {
            code = code c
            if (c == quote) { quote = ""; mask = mask c } else mask = mask "_"
          } else if (two == "//") {
            break
          } else if (two == "/*") {
            block = 1; i++
            code = code " "; mask = mask " "
          } else if (c == "/" && (len = regex(substr(line, i)))) {
            code = code substr(line, i, len)
            mask = mask sprintf("%" len "s", "")
            i += len - 1
          } else if (c == "}" && depth && !braces[depth]) {
            depth--
            quote = "`"
            code = code c; mask = mask c
          } else {
            if (c == "{" && depth) braces[depth]++
            if (c == "}" && depth) braces[depth]--
            if (c == "(") control[++parens] = (mask ~ /(^|[^A-Za-z0-9_$.])(if|while|for|for[[:space:]]+await)[[:space:]]*$/)
            if (c == ")") closedcontrol = parens ? control[parens--] : 0
            if (c == "\047" || c == "\"" || c == "`") quote = c
            code = code c; mask = mask c
          }
        }
        if (quote != "`" && !cont) quote = ""
      }
      # The length of the regex literal str starts with, or 0 for a division: a
      # regex follows an operator, an opening bracket, return, the ) of a
      # condition or nothing, and closes on its own line. A ! right after a
      # value is a non-null assertion, and ++ and -- end a value too.
      function regex(str,   before) {
        before = mask
        sub(/[[:space:]]+$/, "", before)
        if (before ~ /([A-Za-z0-9_$\]\)]!+|\+\+|--)$/) return 0
        if (before ~ /\)$/) { if (!closedcontrol) return 0 }
        else if (before !~ /(^|[-(,=:!&|?{};+*%<>~^[]|return)$/) return 0
        if (match(str, /^\/(\\.|\[(\\.|[^]\\])*\]|[^\/\\[])+\//)) return RLENGTH
        return 0
      }
      # Prints the tool name str starts with.
      function leading(str,   m) {
        if (match(str, /^[[:space:]]*["\047](hadron|amalit)_[a-z0-9_]+["\047]/)) {
          m = substr(str, RSTART, RLENGTH)
          gsub(/[[:space:]"\047]/, "", m)
          print m
        }
      }
      # A file that ends inside a comment or a template string was not followed,
      # and the registrations after that point would be missing.
      function closed() {
        if (file != "" && (block || quote != "" || depth)) {
          print "gen-tools-manifest: unclosed comment or template string in " file > "/dev/stderr"
          failed = 1
        }
        block = 0; quote = ""; pending = 0; depth = 0; parens = 0
      }
      FNR == 1 { closed(); file = FILENAME }
      {
        scan($0)
        if (pending && code !~ /^[[:space:]]*$/) { leading(code); pending = 0 }
        at = 0
        while (match(substr(mask, at + 1), /server\.tool\(/)) {
          start = at + RSTART
          at = start + RLENGTH - 1
          if (start > 1 && substr(mask, start - 1, 1) ~ /[A-Za-z0-9_$]/) continue
          rest = substr(code, at + 1)
          if (rest ~ /^[[:space:]]*$/) pending = 1
          else leading(rest)
        }
      }
      END { closed(); exit failed }
    ' \
    | LC_ALL=C sort -u | LC_ALL=C comm -23 - <(printf '%s\n' "$disabled")

  # Runner tools: the RunToolDef.name field. (Runner/integration tools under
  # neither prefix — e.g. ha__*, twilio_* — are out of scope: a spec can only
  # drift on a hadron_* or amalit_* token.)
  if [ "${#runner[@]}" -gt 0 ]; then
    grep -rhoE "name:[[:space:]]*['\"](hadron|amalit)_[a-z0-9_]+['\"]" "${runner[@]}" | grep -oE "(hadron|amalit)_[a-z0-9_]+" || :
  fi
} | LC_ALL=C sort -u
