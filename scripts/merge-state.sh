#!/usr/bin/env bash
# Report merge state for this worktree, and verify it matches the Task 2 archive.
#
# Why this exists: in a git worktree, `.git` is a FILE, not a directory, so a
# check like `[ -f .git/MERGE_HEAD ]` can never be true and silently reports
# "no merge in progress" even mid-merge. Always resolve the real git dir via
# `git rev-parse --git-dir`.
#
# Usage: scripts/merge-state.sh
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.." || exit 2

GD=$(git rev-parse --git-dir)
WS=".superpowers/sdd/2026-11-04-upstream-sync-classic-removal"
EXPECT_FILES=197
EXPECT_RECORDS=201

printf 'git-dir      : %s\n' "$GD"
printf 'branch       : %s\n' "$(git rev-parse --abbrev-ref HEAD)"
printf 'HEAD         : %s\n' "$(git log --oneline -1)"

if [ -f "$GD/MERGE_HEAD" ]; then
  printf 'merge        : IN PROGRESS (MERGE_HEAD %s)\n' \
    "$(cut -c1-9 < "$GD/MERGE_HEAD")"
else
  printf 'merge        : not in progress\n'
fi

unmerged=$(git diff --name-only --diff-filter=U | wc -l | tr -d ' ')
printf 'conflicts    : %s files\n' "$unmerged"
printf 'dirty (non-U): %s\n' \
  "$(git status --porcelain | grep -vcE '^(UU|AA|AU|UD|DU|UA|DD)' || true)"
printf 'untracked    : %s\n' \
  "$(git status --porcelain --untracked-files=all | grep -c '^??' || true)"

# Compare against the Task 2 archive when mid-merge.
if [ -f "$GD/MERGE_HEAD" ] && [ -f "$WS/u-files.txt" ]; then
  echo
  if [ "$unmerged" -eq "$EXPECT_FILES" ]; then
    printf 'file count   : %s == %s expected  OK\n' "$unmerged" "$EXPECT_FILES"
  else
    printf 'file count   : %s != %s expected  MISMATCH\n' "$unmerged" "$EXPECT_FILES"
  fi
  git diff --name-only --diff-filter=U | sort > /tmp/ms_now.txt
  if diff -q "$WS/u-files.txt" /tmp/ms_now.txt >/dev/null; then
    printf 'file list    : identical to Task 2 archive  OK\n'
  else
    printf 'file list    : DIFFERS from Task 2 archive\n'
    diff "$WS/u-files.txt" /tmp/ms_now.txt | head -10 | sed 's/^/    /'
  fi
  if [ -f "$WS/merge-head.txt" ]; then
    want=$(cat "$WS/merge-head.txt"); got=$(cat "$GD/MERGE_HEAD")
    [ "$want" = "$got" ] \
      && printf 'MERGE_HEAD   : matches archive  OK\n' \
      || printf 'MERGE_HEAD   : %s != archived %s\n' "${got:0:9}" "${want:0:9}"
  fi
  printf 'expected recs: %s (grep -c CONFLICT on merge output)\n' "$EXPECT_RECORDS"
fi

# Resolution progress, useful while working through a bucket.
if [ "$unmerged" -gt 0 ]; then
  echo
  echo 'remaining conflicts by area:'
  git diff --name-only --diff-filter=U \
    | sed -E 's|^(web/classic)/.*|\1/|; s|^(web)/.*|\1/|; s|^([a-z]+)/.*|\1/|' \
    | sort | uniq -c | sort -rn | sed 's/^/    /'
fi
