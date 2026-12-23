#!/usr/bin/env bash
# guard_test.sh: the cases guard.sh must let through and the ones it must
# stop. Run it from anywhere: bash .claude/hooks/guard_test.sh
#
# It runs guard.sh with a made-up home and project directory, and with
# SOCIOLIBS_POLICY_EDIT unset, so the result does not depend on the machine.
# The last part, which repository a command is for, uses real repositories in
# a temporary directory. Cases do not depend on each other and run a few at a
# time.
set -uo pipefail

guard="${GUARD:-$(cd "$(dirname "$0")" && pwd)/guard.sh}" # GUARD=<path>: another copy
export HOME=/home/tester
export CLAUDE_PROJECT_DIR=/work/socio-libs
unset SOCIOLIBS_POLICY_EDIT
mem="$HOME/.claude/projects/-work-socio-libs/memory"

tmp="$(cd "$(mktemp -d)" && pwd -P)" || exit 1
trap 'rm -rf "$tmp"' EXIT
: >"$tmp/failures"
cwd="" # the directory the call says it runs in; "" when it says nothing
cases=0
run() { # run <tool> <field> <value>: guard.sh's exit code for that call
  jq -n --arg t "$1" --arg f "$2" --arg v "$3" --arg d "$cwd" \
    '{tool_name: $t, tool_input: {($f): $v}} + (if $d == "" then {} else {cwd: $d} end)' \
    | "$guard" 2>/dev/null
}
expect() { # expect <exit code> <tool> <field> <value>
  local want="$1" got; shift
  run "$@"; got=$?
  [[ $got == "$want" ]] || echo "FAIL ($1, in ${cwd:-no directory}): $3 (exit $got, want $want)" >>"$tmp/failures"
}
start() { # start <expect's arguments>: in the background, eight at a time
  expect "$@" &
  cases=$((cases + 1))
  [[ $((cases % 8)) != 0 ]] || wait
}
allow() { start 0 "$@"; } # allow <tool> <field> <value>
block() { start 2 "$@"; } # block <tool> <field> <value>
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
bash_block 'git push origin main; echo done'
bash_block '(git push origin main)'
bash_block 'git push --force origin fix-scrub'
bash_block 'git push origin --tags'
bash_allow 'git push -u origin fix-scrub:fix-scrub'
bash_allow 'git stash push -m wip'
bash_block 'git tag v0.2.0'
bash_block '(git tag v0.2.0)'
bash_allow 'git tag -l'
bash_block 'gh pr merge 3'
bash_allow 'gh pr view 3'

# 4. Which repository a command is for. $ours is this one, $tree a worktree
# of it and $clone another clone; $other is somebody else's business.
wait
export HOME="$tmp/home" CLAUDE_PROJECT_DIR="$tmp/socio-libs"
ours="$CLAUDE_PROJECT_DIR" tree="$tmp/tree" clone="$tmp/clone" other="$tmp/other" plain="$tmp/plain"
new_repo() { # new_repo <dir> <remote>
  git init -q -b main "$1" && git -C "$1" remote add origin "$2" \
    && git -C "$1" -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false commit -q --allow-empty -m x
}
mkdir -p "$HOME/.claude" "$plain" \
  && new_repo "$ours" git@github.com:sociodo/socio-libs.git \
  && new_repo "$clone" https://github.com/Sociodo/Socio-Libs \
  && new_repo "$other" git@github.com:sociodo/other.git \
  && git -C "$ours" worktree add -q -b side "$tree" \
  && mkdir -p "$other/sub" "$other/.claude" "$ours/.claude" \
  && ln -s "$ours/.claude" "$other/sub/.claude" \
  || { echo "guard_test: could not set up the repositories"; exit 1; }

# Another repository: merges, tags, branches and releases pass.
cwd="$ours"
bash_allow "git -C $other push origin main"
bash_allow "git -C $other push"
bash_allow "git -C $other push --force origin fix"
bash_allow "git -C $other push origin --delete old-branch"
bash_allow "git -C $other push origin v1.2.0"
bash_allow "git -C $other tag v1.2.0"
bash_allow "git -C $other tag -d v1.2.0"
bash_allow "git -C $other/sub tag v1.2.0"
bash_allow "git -C '$other' tag v1.2.0"
bash_allow "git -C ../other tag v1.2.0"
bash_allow "git -C $other config commit.gpgsign false"
bash_allow "cd $other && git push origin main"
bash_allow "cd $other && git tag v1.2.0 && git push origin v1.2.0"
bash_allow "cd $other
git merge --no-ff fix
git push origin main"
bash_allow "(cd $other && git push origin main)"
bash_allow "rtk git -C $other push origin main"
bash_allow 'gh pr merge 3 --merge --repo sociodo/other'
bash_allow 'gh pr merge 3 --merge --repo=sociodo/other'
bash_allow 'gh pr merge 3 -R sociodo/other --delete-branch'
bash_allow 'gh pr merge https://github.com/sociodo/other/pull/3 --merge'
bash_allow 'gh release create v1 --repo sociodo/other'
bash_allow 'gh repo edit sociodo/other --delete-branch-on-merge'
bash_allow 'gh api -X DELETE repos/sociodo/other/git/refs/heads/old'
bash_allow "cd $other && gh pr merge 3 --merge"
bash_allow "echo x > $other/.github/workflows/ci.yml"
allow Write file_path "$other/.github/workflows/ci.yml"
allow Edit file_path "$other/.claude/settings.json"
cwd="$other"
bash_allow 'git push origin main'
bash_allow 'git tag v1.2.0'
bash_allow 'gh pr merge 3 --merge'
bash_allow 'echo x > .github/workflows/ci.yml'

# This repository, whichever way it is reached.
bash_block "git -C $ours push origin main"
bash_block "git -C ../socio-libs tag v1.2.0"
bash_block "git -C $tree push origin main"
bash_block "git -C $tree tag v1.2.0"
bash_block "git -C $clone push origin main"
bash_block "cd $ours && git push origin main"
bash_block "cd $tree && gh pr merge 3"
bash_block "(cd $other) && cd $ours && git tag v1.2.0"
bash_block 'gh pr merge 3 --repo sociodo/socio-libs'
bash_block 'gh pr merge 3 -R Sociodo/Socio-Libs'
bash_block 'gh pr merge 3 --repo github.com/sociodo/socio-libs'
bash_block 'gh pr merge https://github.com/sociodo/socio-libs/pull/3'
bash_block 'gh api -X DELETE repos/sociodo/socio-libs/git/refs/heads/old'
bash_block 'gh release create v1 --repo sociodo/socio-libs'
bash_block 'git push git@github.com:sociodo/socio-libs.git HEAD:main'
bash_block "git push $ours HEAD:main"
bash_block "echo x > $ours/.github/workflows/ci.yml"
bash_block "echo x > $tree/.claude/settings.json"
bash_block "echo x > $other/sub/.claude/settings.json"
block Write file_path "$tree/.github/workflows/ci.yml"
block Write file_path "$clone/SECURITY.md"
block Write file_path "$other/../socio-libs/.claude/settings.json"
cwd="$ours"
bash_block 'git push origin main'
bash_block 'git tag v1.2.0'
bash_block 'gh pr merge 3 --merge'
cwd="$tree"
bash_block 'git push origin main'
bash_block 'gh pr merge 3 --merge'

# Both at once: the part for this repository is still blocked.
cwd="$ours"
bash_block "git -C $other push origin main; git push origin main"
bash_block "git -C $other tag v1 && git tag v1"
bash_block "gh pr merge 3 --repo sociodo/other && gh pr merge 3"
bash_block "(cd $other && git push origin main); git push origin main"
bash_block "cd $other && true; cd $ours; git push origin main"
bash_block "cd $other | true; git push origin main"
bash_block "false && cd $other; git push origin main"

# What cannot be read for sure counts as this repository.
bash_block 'git -C "$REPO" push origin main'
bash_block 'cd "$REPO" && git push origin main'
bash_block 'gh pr merge 3 --repo "$REPO"'
bash_block "cd $other && bash -c 'cd $ours; git push origin main; true'"
bash_block "cd $tmp/missing && git push origin main"
bash_block "git -C $other push origin \"\$(git tag v1)\""
bash_block "git -C $other --git-dir=$ours/.git push origin main"
bash_block "GIT_DIR=$ours/.git git -C $other push origin main"
bash_block "GH_REPO=sociodo/socio-libs gh pr merge 3 --repo sociodo/other"
bash_block "git -C $plain push origin main"
bash_block "git -C $other config --global commit.gpgsign false"
bash_block "git -C $other push origin main 'unclosed"

# Text is not a command, and ~/.claude/ stays guarded from anywhere.
cwd="$other"
bash_allow "git commit -m 'then git push origin main'"
bash_allow "gh pr create --repo sociodo/other --body 'after: git tag v1; gh pr merge 3'"
bash_block 'echo "{}" > ~/.claude/settings.json'
block Write file_path "$HOME/.claude/settings.json"

wait
if [[ -s "$tmp/failures" ]]; then sort "$tmp/failures"; exit 1; fi
echo "guard_test: all $cases cases pass"
