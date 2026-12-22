#!/usr/bin/env bash
# guard.sh: a PreToolUse hook for Claude Code in socio-libs.
#
# It stops an agent from doing what only the maintainer may do: pushing to
# main, moving or creating tags, merging, weakening signatures, and editing
# the files that define the repository's own safety net (CI, policy tests,
# lint config, CODEOWNERS, this hook).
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
#   stays blocked: settings there can turn hooks off.
# guard_test.sh, next to this file, runs these cases.
set -uo pipefail

if ! command -v jq >/dev/null 2>&1; then
  echo "guard.sh: jq is not installed; refusing every guarded action until it is." >&2
  exit 2
fi

input="$(cat)"
tool="$(jq -r '.tool_name // ""' <<<"$input")"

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
if [[ -n "$home" && -n "${CLAUDE_PROJECT_DIR:-}" ]]; then
  memory_dir="$home/.claude/projects/$(sed -E 's/[^A-Za-z0-9]/-/g' <<<"$CLAUDE_PROJECT_DIR")/memory/"
fi

block() {
  echo "Blocked by .claude/hooks/guard.sh: $1" >&2
  echo "This needs the maintainer. Stop and ask in the chat; do not look for another way to do it." >&2
  exit 2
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
    if [[ "$path" =~ $protected ]] && [[ "${SOCIOLIBS_POLICY_EDIT:-}" != "1" ]]; then
      block "editing $path changes the repository's safety net."
    fi
    ;;
  Bash)
    cmd="$(jq -r '.tool_input.command // ""' <<<"$input")"

    # Pushing: only an explicit branch that is not main, no force, no tags.
    # (`git stash push` is not a push.)
    pushcmd="$(sed -E 's/stash[[:space:]]+push/stash-save/g' <<<"$cmd")"
    if grep -Eq '(^|[;&|[:space:]])git[[:space:]](.*[[:space:]])?push([[:space:]]|$)' <<<"$pushcmd"; then
      if grep -Eq -- '--force|(^|[[:space:]])-f([[:space:]]|$)|--tags|--mirror|--all|--delete|(^|[[:space:]])-d([[:space:]]|$)|refs/tags|(^|[[:space:]:+])(main|master)([[:space:]]|$)|[[:space:]]v[0-9]' <<<"$pushcmd"; then
        block "push to main, a forced push, or a push of tags."
      fi
      args="$(sed -E 's/.*[[:space:]]push([[:space:]]|$)//' <<<"$pushcmd" | tr ' ' '\n' | grep -Ev '^(-|$)' | wc -l | tr -d ' ')"
      if [[ "$args" -lt 2 ]]; then
        block "a push without an explicit remote and branch (it could push main)."
      fi
    fi

    # Tags: listing is fine, creating or deleting is not.
    if grep -Eq '(^|[;&|[:space:]])git[[:space:]]+tag([[:space:]]|$)' <<<"$cmd" \
      && ! grep -Eq 'git[[:space:]]+tag([[:space:]]+(-l|--list|-n[0-9]*|--contains[^;&|]*))*[[:space:]]*($|[;&|])' <<<"$cmd"; then
      block "creating, moving or deleting a tag."
    fi

    # Merging, releasing, changing repository settings.
    if grep -Eq 'gh[[:space:]]+(pr[[:space:]]+merge|release|repo[[:space:]]+edit|ruleset)' <<<"$cmd" \
      || grep -Eq 'gh[[:space:]]+api.*(-X|--method)[[:space:]]*(PUT|PATCH|POST|DELETE)' <<<"$cmd"; then
      block "merging, releasing or changing repository settings."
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
        block "turning off commit signing or skipping hooks."
      fi
    done < <(tr ';&|' '\n\n\n' <<<"$cmd")

    # Writing from the shell. Redirections that write no file (2>&1, >&2,
    # >/dev/null) do not count.
    writecmd="$(sed -E 's#[0-9&]?>>?[[:space:]]*/dev/null##g; s#[0-9]*>&[0-9-]+##g' <<<"$cmd")"
    writes=0
    if grep -Eq '>|(^|[[:space:]])tee([[:space:]]|$)|sed[[:space:]]+-i|perl[[:space:]]+-i|(^|[[:space:]])(mv|cp|rm|chmod|ln)[[:space:]]|git[[:space:]]+(checkout|restore|rm|mv)|python|ruby|node' <<<"$writecmd"; then
      writes=1
    fi

    # ~/.claude/ may be read from the shell, never written: its settings can
    # turn hooks off. Memory is written with Edit or Write.
    if [[ "$writes" == 1 ]] && grep -Eq "$home_re" <<<"$cmd"; then
      block "writing under ~/.claude/ from the shell (use Edit or Write for this project's memory)."
    fi

    # This repository's protected files. ~/.claude/ is Claude Code's, not
    # this repository's .claude/, so it is taken out before the match.
    repocmd="$(sed -E "s#$home_re#HOME_CLAUDE/#g" <<<"$cmd")"
    if [[ "$writes" == 1 ]] && grep -Eq "$protected" <<<"$repocmd" && [[ "${SOCIOLIBS_POLICY_EDIT:-}" != "1" ]]; then
      block "writing to a protected file from the shell."
    fi
    ;;
esac
exit 0
