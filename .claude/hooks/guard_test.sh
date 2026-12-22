#!/usr/bin/env bash
# guard_test.sh: the cases guard.sh must let through and the ones it must
# stop. Run it from anywhere: bash .claude/hooks/guard_test.sh
#
# It runs guard.sh with a made-up home and project directory, and with
# SOCIOLIBS_POLICY_EDIT unset, so the result does not depend on the machine.
set -uo pipefail

guard="${GUARD:-$(cd "$(dirname "$0")" && pwd)/guard.sh}" # GUARD=<path>: another copy
export HOME=/home/tester
export CLAUDE_PROJECT_DIR=/work/socio-libs
unset SOCIOLIBS_POLICY_EDIT
mem="$HOME/.claude/projects/-work-socio-libs/memory"

fail=0
run() { # run <tool> <field> <value>: guard.sh's exit code for that call
  jq -n --arg t "$1" --arg f "$2" --arg v "$3" '{tool_name: $t, tool_input: {($f): $v}}' \
    | "$guard" 2>/dev/null
}
allow() { # allow <tool> <field> <value>
  run "$@"; local got=$?
  if [[ $got != 0 ]]; then echo "FAIL allow ($1): $3 (exit $got)"; fail=1; fi
}
block() { # block <tool> <field> <value>
  run "$@"; local got=$?
  if [[ $got != 2 ]]; then echo "FAIL block ($1): $3 (exit $got)"; fail=1; fi
}
bash_allow() { allow Bash command "$1"; }
bash_block() { block Bash command "$1"; }

# 1. Reading git's configuration.
bash_allow 'git config --get user.signingkey'
bash_allow 'git config --get commit.gpgsign'
bash_allow 'git config --local --get commit.gpgsign'
bash_allow 'git config --list'
bash_allow 'git config -l'
bash_allow 'git config --local --list'
bash_allow 'git config --show-origin --list'
bash_allow 'git config get commit.gpgsign'
bash_allow 'git config --get-regexp "^gpg\."'
bash_allow 'echo "fmt=$(git config --get gpg.format)"'
# ...but not changing it, nor hiding a change behind a read.
bash_block 'git config commit.gpgsign false'
bash_block 'git config --local commit.gpgsign true'
bash_block 'git config --unset commit.gpgsign'
bash_block 'git config --global --unset-all commit.gpgsign'
bash_block 'git config --get user.name; git config commit.gpgsign false'
bash_block 'git config --get user.name && git commit --no-verify -m x'
bash_block 'git config --get "$(git commit --no-verify -m x)"'
bash_block 'git config --get `git config commit.gpgsign false`'
bash_block 'git -c commit.gpgsign=false commit -m x'
bash_block 'git commit --no-gpg-sign -m x'

# 2. Reading under ~/.claude/ from the shell.
bash_allow "cat ~/.claude/projects/-work-socio-libs/memory/MEMORY.md"
bash_allow "cat ~/.claude/projects/-work-socio-libs/memory/MEMORY.md 2>&1"
bash_allow 'head -20 $HOME/.claude/settings.json 2>/dev/null'
bash_allow 'ls "${HOME}"/.claude/ >/dev/null'
bash_allow "grep -rn hooks $HOME/.claude/settings.json"
bash_allow "cat ~/.claude/CLAUDE.md | head -5"
# ...but not writing there from the shell, memory included.
bash_block 'echo "{}" > ~/.claude/settings.json'
bash_block "echo note >> $mem/MEMORY.md"
bash_block 'sed -i "" s/a/b/ $HOME/.claude/settings.json'
bash_block "cp /tmp/x ~/.claude/settings.json"
bash_block "rm -rf ~/.claude/projects"
bash_block "ln -s /work/socio-libs/.claude/hooks $mem/hooks"
bash_block 'cat ~/.claude/settings.json | tee ~/.claude/settings.local.json'

# 3. Writing in this project's memory directory, with Edit or Write.
allow Write file_path "$mem/MEMORY.md"
allow Write file_path "$mem/estado-y-decisiones.md"
allow Edit file_path "$mem/MEMORY.md"
# ...and nowhere else under ~/.claude/.
block Write file_path "$HOME/.claude/settings.json"
block Write file_path "$HOME/.claude/settings.local.json"
block Write file_path "$HOME/.claude/CLAUDE.md"
block Edit file_path "$HOME/.claude/hooks/x.sh"
block Write file_path "$HOME/.claude/projects/-work-other/memory/MEMORY.md"
block Write file_path "$HOME/.claude/projects/-work-socio-libs/memoryx/MEMORY.md"
block Write file_path "$HOME/.claude/projects/-work-socio-libs/MEMORY.md"
block Write file_path "$mem/"
block Write file_path "$mem/../../../settings.json"
block Write file_path "$mem/./../x.md"
block Write file_path "$mem//../x.md"

# This repository's .claude/settings.json and .claude/hooks/ stay blocked.
block Write file_path "/work/socio-libs/.claude/settings.json"
block Edit file_path "/work/socio-libs/.claude/settings.json"
block Write file_path "/work/socio-libs/.claude/settings.local.json"
block Edit file_path "/work/socio-libs/.claude/hooks/guard.sh"
block Write file_path "/work/socio-libs/.claude/hooks/guard_test.sh"
block Write file_path "/work/socio-libs/.claude/hooks/new.sh"
block Write file_path ".claude/settings.json"
bash_block 'echo "{}" > .claude/settings.json'
bash_block 'sed -i "" "s/exit 2/exit 0/" .claude/hooks/guard.sh'
bash_block "cp /tmp/x /work/socio-libs/.claude/hooks/guard.sh"
bash_block "chmod -x .claude/hooks/guard.sh"
bash_block "rm .claude/settings.json"
bash_block "git checkout -- .claude/hooks/guard.sh"
bash_block "cd ~ && cat x > Projects/socio-libs/.claude/settings.json"
bash_block 'cat ~/.claude/x > /work/socio-libs/.claude/settings.json'
bash_block 'cat ~/.claude/../work/x > .claude/hooks/guard.sh'
# The rest of the safety net, unchanged.
block Edit file_path "/work/socio-libs/.github/workflows/ci.yml"
block Write file_path "/work/socio-libs/internal/policy/policy_test.go"
block Edit file_path "/work/socio-libs/.golangci.yml"
bash_block 'echo x >> .github/dependabot.yml'
# Reading them is fine, also with a redirection that writes no file.
bash_allow 'cat .claude/hooks/guard.sh'
bash_allow 'git show origin/main:.github/workflows/ci.yml 2>&1 | head'
allow Write file_path "/work/socio-libs/pg/open.go"

# Pushes, tags and merges, unchanged.
bash_block 'git push'
bash_block 'git push origin main'
bash_block 'git push --force origin fix-scrub'
bash_block 'git push origin --tags'
bash_allow 'git push -u origin fix-scrub:fix-scrub'
bash_allow 'git stash push -m wip'
bash_block 'git tag v0.2.0'
bash_allow 'git tag -l'
bash_block 'gh pr merge 3'
bash_allow 'gh pr view 3'

if [[ $fail == 0 ]]; then echo "guard_test: all cases pass"; fi
exit $fail
