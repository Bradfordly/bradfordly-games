# bradfordly-games

On-demand game server hosting on AWS, infrastructure defined with AWS CDK.

## Work tracking

- All work starts as a GitHub issue in this repo, added to the [v1 project](https://github.com/users/Bradfordly/projects/8).
- The v1 project is the road to the 1.0 release. Milestones (`v0.0`, `v0.1`, …) track major/minor progress toward it.
- Board columns (the project's `Status` field): `Planning` → `In-progress` → `Review` → `Done`.
  - Move an issue to `In-progress` when work starts and to `Review` when its PR is opened. Closing or merging moves it to `Done`.
- Every tracked issue gets exactly one type label: `feature`, `bug`, `documentation`, or `config change`.
- Only issues go on the project and only issues get labels and milestones. Never add PRs to the project or give them labels or milestones; the issue carries the status.
- One issue per branch/PR. Reference the issue in the PR body (`Closes #N`). When the PR opens, move the issue to `Review`.

## Software factory

Issues labeled `factory` are turned into reviewed pull requests by the Antigravity software factory plugin (`.factory/config`, `.factory/checks.sh`, `.factory/learnings.md`):

- **Intake & Design:** `factory-intake` triages issues (risk, `ui`/`security` surfaces, scope); `factory-designer` proposes ADRs under `docs/adr/` when architectural forks arise.
- **Spec & Build:** `factory-spec` defines numbered, checkable acceptance criteria; `factory-builder` implements test-first in a dedicated `git worktree` on `factory/<n>-<slug>` and runs `.factory/checks.sh`.
- **Review & Approval:** `factory-code-reviewer` and `factory-security-reviewer` review every gated PR in parallel; `factory-approver` verifies spec fit and merge triggers before `factory merge`.
- **Learning:** `factory-retro` harvests reusable review feedback into `.factory/learnings.md`. Read `.factory/learnings.md` alongside this file.

## Engineering principles

- KISS and YAGNI first: build for the current milestone, not hypothetical ones. DRY only once duplication is real (rule of three).
- 12-factor: config via environment, stateless processes, backing services as attached resources, dev/prod parity.
- Security findings come from scanners (`osv-scanner`, Trivy, `cdk-nag`), not from model memory.
- Pin third-party GitHub Actions to full commit SHAs.

## Git

- Branch names: `<type>/<short-desc>` where type is `feat`, `fix`, `docs`, or `chore` (factory jobs use `factory/<n>-<slug>`).
- Do not add `Co-Authored-By` trailers or otherwise attribute AI assistants in commits or PRs.
