#!/usr/bin/env bash
# Proves a branch is good. The factory's gate runs this from the job's worktree,
# so paths are relative to the working directory, not to this script.
set -euo pipefail

# These commands run branch code and need no credentials, so don't hand it any.
# This is not a sandbox: it only removes the defaults.
unset AWS_PROFILE AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN GH_TOKEN GITHUB_TOKEN
export AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null AWS_EC2_METADATA_DISABLED=true

(
  cd infra
  npm ci --no-audit --no-fund
  npm run build
  npm test -- --ci
  npx cdk synth --quiet
)

# Skipped only while backend/ doesn't exist (#39), so branches cut before it still pass.
if [ -d backend ]; then
  (
    cd backend
    go vet ./...
    # Go's test cache ignores changes to files outside the module, such as catalog/, so skip it.
    go test -count=1 ./...
    # A plain build of a single command leaves its binary in the worktree.
    go build -o /dev/null ./...
  )
fi
