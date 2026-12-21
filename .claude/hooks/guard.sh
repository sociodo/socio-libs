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
set -uo pipefail

if ! command -v jq >/dev/null 2>&1; then
  echo "guard.sh: jq is not installed; refusing every guarded action until it is." >&2
  exit 2
fi

input="$(cat)"
tool="$(jq -r '.tool_name // ""' <<<"$input")"

protected='(^|[/[:space:]"'"'"'=])(\.github/|\.claude/|internal/policy/|\.golangci\.yml|SECURITY\.md|CODEOWNERS)'

block() {
  echo "Blocked by .claude/hooks/guard.sh: $1" >&2
  echo "This needs the maintainer. Stop and ask in the chat; do not look for another way to do it." >&2
  exit 2
}

case "$tool" in
  Edit|Write|MultiEdit|NotebookEdit)
    path="$(jq -r '.tool_input.file_path // .tool_input.notebook_path // ""' <<<"$input")"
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

    # Weakening signatures or skipping hooks.
    if grep -Eq 'gpgsign[[:space:]=]*false|--no-gpg-sign|--no-verify|commit\.gpgsign' <<<"$cmd"; then
      block "turning off commit signing or skipping hooks."
    fi

    # Writing to protected files from the shell.
    if grep -Eq "$protected" <<<"$cmd" && [[ "${SOCIOLIBS_POLICY_EDIT:-}" != "1" ]] \
      && grep -Eq '>|(^|[[:space:]])tee([[:space:]]|$)|sed[[:space:]]+-i|perl[[:space:]]+-i|(^|[[:space:]])(mv|cp|rm|chmod|ln)[[:space:]]|git[[:space:]]+(checkout|restore|rm|mv)|python|ruby|node' <<<"$cmd"; then
      block "writing to a protected file from the shell."
    fi
    ;;
esac
exit 0
