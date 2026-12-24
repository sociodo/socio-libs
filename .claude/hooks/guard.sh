#!/usr/bin/env bash
# guard.sh: a PreToolUse hook for Claude Code in socio-libs.
#
# It stops an agent from doing what only the maintainer may do: pushing to
# main, moving or creating tags, merging, weakening signatures, and editing
# the files that define the repository's own safety net (CI, policy tests,
# lint config, CODEOWNERS, this hook).
#
# Only for this repository. A session here also works on other ones, and
# their merges, tags and branches are not this hook's business. "This
# repository" is every worktree of it and every clone with a remote that
# points to it, not only the project directory: a push from a worktree
# reaches the same main.
#
# How it tells: a command is first checked as if it were for this
# repository. When it would be blocked, the parts that are PROVEN to be for
# another one are taken out, and what is left is checked again. The proof is
#   git   the repository of -C <path>, or of the directory the command runs
#         in (git -C <path> rev-parse --show-toplevel, and its remotes);
#   gh    --repo, a pull request URL, repos/<owner>/<name> in gh api, or the
#         directory the command runs in;
#   files the repository the path is in.
# A cd to a literal directory counts. Whatever cannot be read for sure (a
# target in a variable, a command substitution, bash -c, a script) is taken
# as this repository: when in doubt, it blocks. Naming the target in the
# command itself (git -C /path/to/other …, gh … --repo owner/other) always
# works.
#
# This is a guardrail, not the lock. The lock is GitHub: branch and tag
# rulesets, required reviews and signed commits. This hook only catches the
# mistake before it reaches GitHub.
#
# Exit 2 blocks the tool call and shows stderr to the agent. To edit the
# protected files on purpose, the maintainer starts Claude Code with
# SOCIOLIBS_POLICY_EDIT=1 in the environment (the agent cannot set it: the
# hook inherits Claude Code's environment, not the agent's shell).
#
# What it lets through on purpose:
# - reading git's configuration (git config --get, --list, get, list);
# - reading anything under ~/.claude/ from the shell (Claude Code's own
#   directory, not this repository's .claude/);
# - writing, with Edit or Write only, in this project's memory directory,
#   ~/.claude/projects/<project>/memory/. Everything else under ~/.claude/
#   stays blocked, although it is not this repository: settings there can
#   turn hooks off, this one included.
# guard_test.sh, next to this file, runs these cases.
set -uo pipefail
export LC_ALL=C # offsets in bytes, the same for awk and for bash

if ! command -v jq >/dev/null 2>&1; then
  echo "guard.sh: jq is not installed; refusing every guarded action until it is." >&2
  exit 2
fi

input="$(cat)"
tool="$(jq -r '.tool_name // ""' <<<"$input")"
project="${CLAUDE_PROJECT_DIR:-}"
start_dir="$(jq -r '.cwd // ""' <<<"$input")"
[[ -n "$start_dir" ]] || start_dir="$project"

protected='(^|[/[:space:]"'"'"'=])(\.github/|\.claude/|internal/policy/|\.golangci\.yml|SECURITY\.md|CODEOWNERS)'

# Claude Code's own directory, as a command may spell it. Only the exact home
# prefix counts: this repository's .claude/ lives under $HOME too, but never
# directly in it.
home="${HOME:-}"
home_re='(~|\$HOME|\$\{HOME\}|"\$HOME"|"\$\{HOME\}"'
if [[ -n "$home" ]]; then
  home_re+="|$(sed -E 's/[][\.*^$+?(){}|/]/\\&/g' <<<"$home")"
fi
home_re+=')/\.claude/'

# This project's memory directory, the one place under ~/.claude/ an agent
# may write. Claude Code names it after the project path, with every
# character that is not a letter or a digit turned into "-".
memory_dir=""
if [[ -n "$home" && -n "$project" ]]; then
  memory_dir="$home/.claude/projects/$(sed -E 's/[^A-Za-z0-9]/-/g' <<<"$project")/memory/"
fi

block() {
  echo "Blocked by .claude/hooks/guard.sh: $1" >&2
  echo "This needs the maintainer. Stop and ask in the chat; do not look for another way to do it." >&2
  echo "(Only socio-libs is guarded. If this is for another repository, name it in the command: git -C /path/to/it …, or gh … --repo owner/name.)" >&2
  exit 2
}

# ---- Which repository ----------------------------------------------------

lower() { tr '[:upper:]' '[:lower:]' <<<"$1"; }

# slugs reads `git remote -v` and prints owner/name for each URL.
slugs() { awk '{print $2}' | tr '[:upper:]' '[:lower:]' | sed -E 's#/+$##; s#\.git$##' | sed -nE 's#^.*[/:]([^/:]+/[^/:]+)$#\1#p' | sort -u; }

common_dir() { git -C "$1" rev-parse --path-format=absolute --git-common-dir 2>/dev/null; }

own_common="" own_slugs="sociodo/socio-libs"
know_this_repository() {
  [[ -n "$project" ]] || return 1
  own_common="$(common_dir "$project")" && [[ -n "$own_common" ]] || return 1
  own_slugs+=$'\n'"$(git -C "$project" remote -v 2>/dev/null | slugs)"
}

# names_ours <text>: the text is, or holds, the owner/name of this repository.
names_ours() {
  local text slug
  text="$(lower "$1")"
  while IFS= read -r slug; do
    [[ -n "$slug" ]] || continue
    slug="${slug//./\\.}"
    [[ "$text" =~ (^|[/:=])$slug($|\.git|[/:#?]) ]] && return 0
  done <<<"$own_slugs"
  return 1
}

# repo_of <dir>: ours, other or none (not inside a work tree).
repo_of() {
  local top slug
  top="$(git -C "$1" rev-parse --show-toplevel 2>/dev/null)" && [[ -n "$top" ]] || { echo none; return; }
  if [[ "$(common_dir "$top")" == "$own_common" ]]; then echo ours; return; fi
  while IFS= read -r slug; do
    if [[ -n "$slug" ]] && names_ours "$slug"; then echo ours; return; fi
  done < <(git -C "$top" remote -v 2>/dev/null | slugs)
  echo other
}

# expand <path>: ~ and $HOME written out. The rest is left as it is.
expand() {
  local p="$1"
  # shellcheck disable=SC2088,SC2016 # the literal text, as the command has it
  case "$p" in
    '~') p="$home" ;;
    '~/'*) p="$home/${p#'~/'}" ;;
    '$HOME'|'$HOME/'*) p="$home${p#'$HOME'}" ;;
    '${HOME}'|'${HOME}/'*) p="$home${p#'${HOME}'}" ;;
  esac
  printf '%s' "$p"
}

# absolute <path> <base>: fails when the path is relative and base unknown.
absolute() {
  local p
  p="$(expand "$1")"
  [[ "$p" == /* ]] || { [[ -n "$2" ]] || return 1; p="$2/$p"; }
  printf '%s' "$p"
}

# flat <absolute path>: without "." and "..", by the text alone.
flat() {
  awk -v p="$1" 'BEGIN { n = split(p, s, "/"); m = 0
    for (i = 1; i <= n; i++) { if (s[i] == "" || s[i] == ".") continue; if (s[i] == "..") { if (m) m--; continue } o[++m] = s[i] }
    for (i = 1; i <= m; i++) r = r "/" o[i]; printf "%s", (r == "" ? "/" : r) }'
}

# file_is_elsewhere <path> <base>: the file is not in this repository, nor
# would be if it were created. A link counts for where it leads.
file_is_elsewhere() {
  local p q dir n
  p="$(absolute "$1" "$2")" || return 1
  for q in "$p" "$(flat "$p")"; do
    n=0
    while [[ -L "$q" && $n -lt 20 ]]; do
      dir="$(readlink "$q")"
      [[ "$dir" == /* ]] && q="$dir" || q="$(dirname "$q")/$dir"
      n=$((n + 1))
    done
    [[ $n -lt 20 ]] || return 1
    dir="$q"
    while [[ ! -d "$dir" ]]; do dir="$(dirname "$dir")"; done
    [[ "$(repo_of "$dir")" != ours ]] || return 1
  done
}

# ---- What a command does -------------------------------------------------

# violation <commands> <writes>: why it is not allowed, in $reason; empty if
# it is. The first text is searched for git and gh, the second for files.
reason=""
violation() {
  local cmd="$1" pushcmd args piece writecmd writes repocmd
  reason=""

  # Pushing: only an explicit branch that is not main, no force, no tags.
  # (`git stash push` is not a push.)
  pushcmd="$(sed -E 's/stash[[:space:]]+push/stash-save/g' <<<"$cmd")"
  if grep -Eq '(^|[;&|([:space:]])git[[:space:]](.*[[:space:]])?push([[:space:]]|$)' <<<"$pushcmd"; then
    if grep -Eq -- '--force|(^|[[:space:]])-f([[:space:]]|$)|--tags|--mirror|--all|--delete|(^|[[:space:]])-d([[:space:]]|$)|refs/tags|(^|[[:space:]:+])(main|master)([[:space:];&|)]|$)|[[:space:]]v[0-9]' <<<"$pushcmd"; then
      reason="push to main, a forced push, or a push of tags."
      return
    fi
    args="$(sed -E 's/.*[[:space:]]push([[:space:]]|$)//' <<<"$pushcmd" | tr ' ' '\n' | grep -Ev '^(-|$)' | wc -l | tr -d ' ')"
    if [[ "$args" -lt 2 ]]; then
      reason="a push without an explicit remote and branch (it could push main)."
      return
    fi
  fi

  # Tags: listing is fine, creating or deleting is not.
  if grep -Eq '(^|[;&|([:space:]])git[[:space:]]+(-C[[:space:]]+[^[:space:]]+[[:space:]]+)*tag([[:space:]]|$)' <<<"$cmd" \
    && ! grep -Eq 'git[[:space:]]+(-C[[:space:]]+[^[:space:]]+[[:space:]]+)*tag([[:space:]]+(-l|--list|-n[0-9]*|--contains[^;&|]*))*[[:space:]]*($|[;&|])' <<<"$cmd"; then
    reason="creating, moving or deleting a tag."
    return
  fi

  # Merging, releasing, changing repository settings.
  if grep -Eq 'gh[[:space:]]+(pr[[:space:]]+merge|release|repo[[:space:]]+edit|ruleset)' <<<"$cmd" \
    || grep -Eq 'gh[[:space:]]+api.*(-X|--method)[[:space:]]*(PUT|PATCH|POST|DELETE)' <<<"$cmd"; then
    reason="merging, releasing or changing repository settings."
    return
  fi

  # Weakening signatures or skipping hooks. The command is checked piece by
  # piece (split at ; & | and newlines), and a piece that only reads git's
  # configuration is skipped: "git config --get commit.gpgsign" changes
  # nothing. A piece with a command substitution is never skipped, since
  # the substitution runs whatever it holds.
  while IFS= read -r piece; do
    if grep -Eq '^[[:space:]]*git[[:space:]]+config([[:space:]]+(--(local|global|system|worktree|show-origin|show-scope|null|name-only|includes|no-includes|type=[^[:space:]]+)|-z))*[[:space:]]+(--get|--get-all|--get-regexp|--get-urlmatch|--list|-l|get|list)([[:space:]]|$)' <<<"$piece" \
      && ! grep -Eq '\$\(|`|<\(|>\(' <<<"$piece"; then
      continue
    fi
    if grep -Eq 'gpgsign[[:space:]=]*false|--no-gpg-sign|--no-verify|commit\.gpgsign' <<<"$piece"; then
      reason="turning off commit signing or skipping hooks."
      return
    fi
  done < <(tr ';&|' '\n\n\n' <<<"$cmd")

  # Writing from the shell. Redirections that write no file (2>&1, >&2,
  # >/dev/null) do not count.
  writecmd="$(sed -E 's#[0-9&]?>>?[[:space:]]*/dev/null##g; s#[0-9]*>&[0-9-]+##g' <<<"$2")"
  writes=0
  if grep -Eq '>|(^|[[:space:]])tee([[:space:]]|$)|sed[[:space:]]+-i|perl[[:space:]]+-i|(^|[[:space:]])(mv|cp|rm|chmod|ln)[[:space:]]|git[[:space:]]+(checkout|restore|rm|mv)|python|ruby|node' <<<"$writecmd"; then
    writes=1
  fi

  # ~/.claude/ may be read from the shell, never written: its settings can
  # turn hooks off. Memory is written with Edit or Write.
  if [[ "$writes" == 1 ]] && grep -Eq "$home_re" <<<"$2"; then
    reason="writing under ~/.claude/ from the shell (use Edit or Write for this project's memory)."
    return
  fi

  # This repository's protected files. ~/.claude/ is Claude Code's, not
  # this repository's .claude/, so it is taken out before the match.
  repocmd="$(sed -E "s#$home_re#HOME_CLAUDE/#g" <<<"$2")"
  if [[ "$writes" == 1 ]] && grep -Eq "$protected" <<<"$repocmd" && [[ "${SOCIOLIBS_POLICY_EDIT:-}" != "1" ]]; then
    reason="writing to a protected file from the shell."
  fi
}

# ---- Which parts are for another repository ------------------------------

# split_command prints one line per simple command of the shell text on
# stdin, fields separated by \037: the separator before it, the one after,
# how many ( ) it is inside, 1 if it runs a command substitution, its offset
# and length, and its words with the quotes removed. Quotes, comments,
# here-documents and $( ) are followed, so that text is not taken for a
# command. If something does not close, it prints "?" and nothing it said
# counts.
split_command() {
  awk '
    function fail() { bad = 1; pos = n + 1 }
    # heredoc: at "<<"; notes the delimiter for the next newline.
    function heredoc(   q, d, c) {
      pos += 2
      if (substr(s, pos, 1) == "-") { pos++; dash = 1 } else dash = 0
      while (substr(s, pos, 1) ~ /[ \t]/) pos++
      while (pos <= n) {
        c = substr(s, pos, 1)
        if (q == "" && c ~ /[ \t\n;&|<>()]/) break
        if (q == "" && (c == "\"" || c == "\047")) q = c
        else if (c == q) q = ""
        else if (c != "\\") d = d c
        pos++
      }
      if (d == "") { fail(); return }
      docs[++ndocs] = d; dashes[ndocs] = dash
    }
    # bodies: at the character after a newline; skips the pending documents.
    function bodies(   i, e, line) {
      for (i = 1; i <= ndocs; i++) {
        while (1) {
          if (pos > n) { fail(); break }
          e = index(substr(s, pos), "\n"); if (!e) e = n - pos + 2
          line = substr(s, pos, e - 1); pos += e
          if (dashes[i]) sub(/^\t+/, "", line)
          if (line == docs[i]) break
        }
      }
      ndocs = 0
    }
    # substitution: just after "$(", "<(" or ">("; ends after its ")".
    function substitution(   c, d, keep) {
      d = 1; keep = ndocs; ndocs = 0
      while (pos <= n && d) {
        c = substr(s, pos, 1)
        if (c == "\\") pos += 2
        else if (c == "\047") single()
        else if (c == "\"") double()
        else if (c == "(") { d++; pos++ }
        else if (c == ")") { d--; pos++ }
        else if (substr(s, pos, 3) == "<<<") pos += 3
        else if (substr(s, pos, 2) == "<<") heredoc()
        else if (c == "\n") { pos++; if (ndocs) bodies() }
        else pos++
      }
      if (d || ndocs) fail()
      ndocs = keep; runs = 1
    }
    function single(   e) {
      e = index(substr(s, pos + 1), "\047")
      if (!e) { fail(); return }
      word = word substr(s, pos + 1, e - 1); pos += e + 1; inword = 1
    }
    function double(   c) {
      pos++; inword = 1
      while (pos <= n) {
        c = substr(s, pos, 1)
        if (c == "\"") { pos++; return }
        if (c == "\\") { word = word substr(s, pos + 1, 1); pos += 2 }
        else if (substr(s, pos, 2) == "$(") { pos += 2; substitution(); word = word "$()" }
        else { if (c == "`") runs = 1; word = word c; pos++ }
      }
      fail()
    }
    function endword() { if (inword) words = words "\037" word; word = ""; inword = 0 }
    function endpiece(sep) {
      endword()
      if (words != "") {
        gsub(/\n/, " ", words)
        out[++no] = before "\037" sep "\037" depth "\037" (runs + 0) "\037" (from - 1) "\037" (last - from + 1) words
        before = sep
      } else if (sep != "nl" && sep != "end") before = sep
      else if (before == "") before = "nl"
      words = ""; runs = 0; from = 0
    }
    { s = s (NR > 1 ? "\n" : "") $0 }
    END {
      n = length(s); pos = 1; before = "nl"; depth = 0
      while (pos <= n) {
        c = substr(s, pos, 1); two = substr(s, pos, 2)
        if (c ~ /[ \t]/) { endword(); pos++; continue }
        if (two == "\\\n") { pos += 2; continue }
        if (c == "#" && !inword) { while (pos <= n && substr(s, pos, 1) != "\n") pos++; continue }
        if (c == "\n") { endpiece("nl"); pos++; if (ndocs) bodies(); continue }
        if (two == "&&" || two == "||") { endpiece(two == "&&" ? "and" : "or"); pos += 2; continue }
        if (c == "|") { endpiece("pipe"); pos += (two == "|&" ? 2 : 1); continue }
        if (c == ";") { endpiece("nl"); pos++; continue }
        if (c == "&" && two != "&>") { endpiece("bg"); pos++; continue }
        if (c == "(") { endpiece("open"); depth++; before = "nl"; pos++; continue }
        if (c == ")") { endpiece("nl"); if (--depth < 0) fail(); before = "close"; pos++; continue }
        if (!from) from = pos
        if (c == "\\") { word = word substr(s, pos + 1, 1); inword = 1; pos += 2 }
        else if (c == "\047") single()
        else if (c == "\"") double()
        else if (two == "$(") { pos += 2; substitution(); word = word "$()"; inword = 1 }
        else if (two == "<(" || two == ">(") { pos += 2; substitution(); word = word "$()"; inword = 1 }
        else if (substr(s, pos, 3) == "<<<") { endword(); pos += 3 }
        else if (two == "<<") { endword(); heredoc() }
        else if (c == ">" || c == "<" || two == "&>") {
          # A redirection: its file is a word of its own.
          if (word !~ /^[0-9]*$/) endword()
          word = ""; inword = 0
          while (substr(s, pos, 1) ~ /[<>&|]/) pos++
        }
        else { if (c == "`") runs = 1; word = word c; inword = 1; pos++ }
        last = pos - 1
      }
      endpiece("end")
      if (bad || depth || ndocs) { print "?"; exit }
      for (i = 1; i <= no; i++) print out[i]
    }'
}

# git_is_elsewhere <dir> <words after git…>: that git command works on
# another repository, and does not reach this one through a remote or a path.
git_is_elsewhere() {
  local dir="$1" sub="" w p
  shift
  while [[ $# -gt 0 ]]; do
    case "$1" in
      -C)
        [[ $# -ge 2 ]] || return 1
        dir="$(absolute "$2" "$dir")" || return 1
        shift 2 ;;
      -c) [[ $# -ge 2 ]] || return 1; shift 2 ;;
      --no-pager|-P|--paginate|-p|--no-optional-locks) shift ;;
      -*) return 1 ;; # --git-dir, --work-tree and what we do not know
      *) sub="$1"; shift; break ;;
    esac
  done
  [[ -n "$sub" && -n "$dir" && -d "$dir" && "$(repo_of "$dir")" == other ]] || return 1
  for w in "$@"; do
    names_ours "$w" && return 1
    case "$sub $w" in
      # Not this or that repository's: every repository's.
      "config --global"*|"config --system"*|"config -f"*|"config --file"*) return 1 ;;
      "push "*)
        p="$(absolute "${w#--repo=}" "$dir")" || return 1
        [[ ! -d "$p" || "$(repo_of "$p")" == other ]] || return 1 ;;
    esac
  done
}

# gh_is_elsewhere <dir> <words after gh…>
gh_is_elsewhere() {
  local dir="$1" group="${2:-}" w next="" named=0 api="" positional=()
  shift 2 || return 1
  for w in "$@"; do
    names_ours "$w" && return 1
    if [[ -n "$next" ]]; then next=""; w="--repo=$w"; fi
    case "$w" in
      -R|--repo) next=1 ;;
      --repo=*|-R?*)
        w="${w#--repo=}"; w="${w#-R}"
        [[ "$w" =~ ^([A-Za-z0-9.:_-]+/)*[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/?$ ]] || return 1
        named=1 ;;
      --org|--org=*|-o) return 1 ;; # a whole organization, this repository included
      -*) ;;
      *) positional+=("$w") ;;
    esac
  done
  [[ -z "$next" ]] || return 1
  if [[ "$group" == api ]]; then
    # The path says it, wherever the command runs.
    for w in ${positional[@]+"${positional[@]}"}; do
      if [[ "$w" =~ ^(https://api\.github\.com)?/?repos/ ]]; then api="$w"; break; fi
    done
    [[ -n "$api" ]] || return 1
    [[ "$api" =~ repos/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/|$) ]] && return 0
    [[ "$api" =~ repos/(\{owner\}|:owner)/(\{repo\}|:repo)(/|$) ]] || return 1
  elif [[ "$named" == 1 ]]; then
    return 0
  elif [[ "$group" == repo ]]; then
    if [[ ${#positional[@]} -ge 2 ]]; then
      [[ "${positional[1]}" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]
      return
    fi
  else
    for w in ${positional[@]+"${positional[@]}"}; do
      [[ "$w" =~ ^https?://[^/]+/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/(pull|issues|releases)/ ]] && return 0
    done
  fi
  [[ -n "$dir" && -d "$dir" && "$(repo_of "$dir")" == other ]]
}

# without_others <command> sets $commands and $files: the command without
# the git and gh calls, and without the file writes, proven to be for another
# repository.
commands="" files=""
without_others() {
  local cmd="$1" lines line from=0 at len raw w kept_cmd kept_file hit is_cd conditional
  local here="$start_dir" sure="$start_dir" stack=() f=() words=()
  commands="$cmd" files="$cmd"
  know_this_repository || return
  # These change which repository git and gh work on, or where ~ is.
  if grep -Eq 'GIT_[A-Z_]+|GH_[A-Z_]+|(^|[[:space:];&|])HOME=' <<<"$cmd" || [[ -n "${GIT_DIR:-}${GIT_WORK_TREE:-}${GH_REPO:-}" ]]; then
    return
  fi
  lines="$(printf '%s\n' "$cmd" | split_command)"
  [[ -n "$lines" && "$lines" != "?" ]] || return
  commands="" files=""
  local depth=0
  while IFS= read -r line; do
    IFS=$'\037' read -r -a f <<<"$line"
    at="${f[4]}" len="${f[5]}" words=("${f[@]:6}")
    raw="${cmd:$at:$len}"
    kept_cmd=1 kept_file=1

    # $here is the directory this piece runs in, "" when it is not known.
    # $sure is the one the list it is in started in: a cd after && may not
    # have run once the list ends. A ( ) keeps its own.
    while [[ $depth -lt ${f[2]} ]]; do stack+=("$here"); depth=$((depth + 1)); sure="$here"; done
    while [[ $depth -gt ${f[2]} ]]; do
      depth=$((depth - 1)); here="${stack[$depth]}"; sure="$here"
      if [[ $depth -gt 0 ]]; then stack=("${stack[@]:0:$depth}"); else stack=(); fi
    done
    case "${f[0]}" in
      and|pipe) ;;
      *) [[ "$here" == "$sure" ]] || here=""; sure="$here" ;;
    esac

    # What may stand in front of a command without changing what it is for.
    # After a keyword it is not certain that it runs.
    conditional=0
    [[ "${f[0]}" == nl || "${f[0]}" == close || "${f[0]}" == bg ]] || conditional=1
    while [[ ${#words[@]} -gt 1 ]]; do
      case "${words[0]}" in
        do|then|else|'!') conditional=1; words=("${words[@]:1}") ;;
        command|time|rtk) words=("${words[@]:1}") ;; # rtk shortens the output of what follows
        proxy) words=("${words[@]:1}") ;;            # rtk proxy
        *) if [[ "${words[0]}" =~ ^[A-Za-z_][A-Za-z0-9_]*= ]]; then words=("${words[@]:1}"); else break; fi ;;
      esac
    done

    is_cd=0
    case "${words[0]}" in
      cd)
        is_cd=1
        if [[ "${f[0]}" == pipe || "${f[1]}" == pipe || "${f[1]}" == bg ]]; then
          : # in a subshell of its own
        elif [[ "${f[0]}" == or ]]; then
          here="" sure=""
        elif [[ ${#words[@]} == 2 && "${words[1]}" != -* && "${f[3]}" == 0 ]] \
          && here="$(absolute "${words[1]}" "$here")" && [[ -d "$here" && -x "$here" ]]; then
          [[ "$conditional" == 1 ]] || sure="$here"
        else
          here="" sure=""
        fi ;;
      pushd|popd|eval|source|.|'{'|if|elif|while|until|for|case|function|select) here="" sure="" ;;
    esac

    # A substitution runs whatever it holds: nothing with one is taken out.
    if [[ "$is_cd" == 0 && "${f[3]}" == 0 ]]; then
      if [[ "${words[0]}" == git ]] && git_is_elsewhere "$here" "${words[@]:1}"; then
        kept_cmd=0
      elif [[ "${words[0]}" == gh ]] && gh_is_elsewhere "$here" "${words[@]:1}"; then
        kept_cmd=0
      fi
      # Its protected files, each a plain path, are all elsewhere. A script in
      # a string is not a path.
      hit=0
      for w in "${words[@]}"; do
        grep -Eq "$protected" <<<"$w" || continue
        hit=1
        if [[ "$w" =~ [[:space:]\"\'\(\)\;] || "$(expand "$w")" == *'$'* ]] || ! file_is_elsewhere "${w#*=}" "$here"; then hit=2; break; fi
      done
      [[ "$hit" != 1 ]] || kept_file=0
      # ~/.claude/ is not this repository, and is guarded all the same.
      if grep -Eq "$home_re" <<<"$raw"; then kept_file=1; fi
    fi

    commands+="${cmd:$from:$((at - from))}" files+="${cmd:$from:$((at - from))}"
    if [[ $kept_cmd == 1 ]]; then commands+="$raw"; else commands+=":"; fi
    if [[ $kept_file == 1 ]]; then files+="$raw"; else files+=":"; fi
    from=$((at + len))
  done <<<"$lines"
  commands+="${cmd:$from}" files+="${cmd:$from}"
}

case "$tool" in
  Edit|Write|MultiEdit|NotebookEdit)
    path="$(jq -r '.tool_input.file_path // .tool_input.notebook_path // ""' <<<"$input")"
    # The memory directory, spelled plainly: no "." or ".." segments and no
    # doubled slashes, so the prefix cannot be walked out of.
    if [[ -n "$memory_dir" && "$path" == "$memory_dir"?* ]] \
      && ! [[ "$path" =~ (^|/)\.\.?(/|$) || "$path" == *//* ]]; then
      exit 0
    fi
    if [[ "$path" =~ $protected && "${SOCIOLIBS_POLICY_EDIT:-}" != "1" ]]; then
      if know_this_repository && file_is_elsewhere "$path" "$start_dir" \
        && [[ -z "$home" || "$(flat "$(absolute "$path" "$start_dir")")/" != "$home/.claude/"* ]]; then
        exit 0
      fi
      block "editing $path changes the repository's safety net."
    fi
    ;;
  Bash)
    cmd="$(jq -r '.tool_input.command // ""' <<<"$input")"
    violation "$cmd" "$cmd"
    if [[ -n "$reason" ]]; then
      without_others "$cmd"
      violation "$commands" "$files"
      [[ -z "$reason" ]] || block "$reason"
    fi
    ;;
esac
exit 0
