#!/usr/bin/env bash
# Proves a branch is good. The factory's gate runs this from the job's worktree,
# so paths are relative to the working directory, not to this script.
set -euo pipefail

cd infra
npm ci --no-audit --no-fund
npm run build
npm test -- --ci
npx cdk synth --quiet
