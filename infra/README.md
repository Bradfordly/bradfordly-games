# infra

AWS CDK app (TypeScript) for bradfordly-games. See [ADR-0001](../docs/adr/0001-cdk-language-and-backend-runtime.md) for why it uses TypeScript.

The stack currently defines the no-instance server-plane resources (single-AZ public-only VPC, catalog-driven security group, retained `games.bradfordly.com` hosted zone with CAA records and NS output, and per-package standard SSM parameters), and synth validates the [game packages](#game-packages).

## Prerequisites

- Node.js 24 (`nvm use` reads [.nvmrc](.nvmrc))
- AWS credentials for the target account, only needed for `diff`, `bootstrap`, and `deploy`

## Commands

Run from `infra/`:

| Command | What it does |
|---|---|
| `npm ci` | Install the locked dependencies |
| `npm run build` | Type-check with `tsc` (no output files) |
| `npm test` | Run Jest unit tests |
| `npx cdk synth` | Synthesize CloudFormation into `cdk.out/` |
| `npx cdk diff` | Compare against the deployed stack |
| `npx cdk bootstrap` | One-time setup per account/region before the first deploy |
| `npx cdk deploy` | Deploy the `BradfordlyGames` stack |

## Configuration

The region is fixed to `us-east-1` ([ADR-0002](../docs/adr/0002-game-server-hosting-model.md)). The target account comes from the environment, not from code:

| Variable | Required | Default | Description |
|---|---|---|---|
| `CDK_DEFAULT_ACCOUNT` | No (for synth) | Set by the CDK CLI from your AWS credentials | Target AWS account ID |

`CDK_DEFAULT_REGION` is unused. When `CDK_DEFAULT_ACCOUNT` is unset, the stack synthesizes for `us-east-1` with an unresolved account token and no context lookups.

Never commit the account ID, because this repo is public. `npm test` fails when a tracked file has one where AWS or CDK usually writes it, such as an ARN, an `account` value or an `aws://` environment. Write `<account>` in docs and examples.

## Game packages

Each game is a manifest, `catalog/<id>.json`, in the repo's [catalog](../catalog). Synth checks every manifest against [package.schema.json](../catalog/package.schema.json) and the other synth rules in [ADR-0004](../docs/adr/0004-game-packages-and-per-server-configuration.md#validation), including the package parameter ARN check. Any bad manifest fails `npx cdk synth`, with an error that lists each file and problem.

The Go tests in [backend/](../backend) also check every manifest, with the validator and regex engine that production uses. They fail if a package has no sample log lines. Run them from `backend/` with `go test -count=1 ./...`. Without `-count=1`, Go can reuse a cached pass after a manifest changes.

To add a game, follow ["How to add a game package"](../docs/adr/0004-game-packages-and-per-server-configuration.md#how-to-add-a-game-package). Add the game's log lines to `samples` in [manifests_test.go](../backend/internal/catalog/manifests_test.go): at least one line that each signal pattern must match, and at least one chat line that none may match.

A package with `files` also needs a golden write test, which runs `game-agent prepare` through to the written file. Add one beside `TestHytaleConfigGolden` in [golden_linux_test.go](../backend/internal/agent/golden_linux_test.go), with golden files written by hand in `backend/internal/agent/testdata/<id>/`. Cover an existing file and a missing one.

The file writer needs Linux, so its tests, including the golden ones, run only there. On macOS, `go test` skips them without saying so. CI runs them, or use a container from the repo's root:

```sh
docker run --rm --user 1000:1000 -e HOME=/tmp -v "$PWD:/repo:ro" -w /repo/backend golang:1.27.5 go test -count=1 ./...
```

Some limits come from outside the manifests:

| Limit | Where it's set | Value |
|---|---|---|
| Reserved ids, which no package may use | `reservedPackageIds` in the context in [cdk.json](cdk.json). Synth fails without it | `admin`, `api`, `app`, `auth`, `www` |
| Data volume size. All `diskEstimateGiB` values together may use 80% of it | `DATA_VOLUME_GIB` in [lib/host.ts](lib/host.ts) | 20 GiB |
| The host's `ssm-user` uid, which no package may use as its `dataOwner` | `SSM_USER_UID` in [lib/host.ts](lib/host.ts) | 50000 |
| Allowed container capabilities (`capAdd`) | [package.schema.json](../catalog/package.schema.json) | None |

## Security exceptions

### cdk-nag

[cdk-nag](https://github.com/cdklabs/cdk-nag) checks every resource against its `AwsSolutions` rules. Errors, warnings and rules that can't evaluate a value all fail `npx cdk synth`. Fix the resource, or acknowledge the finding with a reason:

```ts
cdk.Validations.of(bucket).acknowledge({
  id: 'AwsSolutions-S1',
  reason: 'Holds only access logs, so logging it would loop',
});
```

- **Acknowledge on the specific resource**: the narrowest construct that has the finding, because an acknowledgement also covers everything beneath it.
- **Give a reason** of at least 10 characters.
- **IAM4, IAM5, RDS16, DOC5 and OS9 need the finding in brackets**, such as `AwsSolutions-IAM5[Resource::*]`. Without it, every such finding on the resource is cleared.
- **Drop the `AwsSolutions::` prefix** that the CLI suggests. It stops cdk-nag warnings anywhere in the app from failing synth.

`npm test` enforces these rules, except that it can't tell whether you chose the narrowest construct. It rejects an acknowledgement on the app, a stack or a wrapper with no resource of its own. It accepts one on a construct such as `Vpc`, where it covers every resource inside, so reviewers check that.

### Vulnerability scanners

[osv-scanner.toml](osv-scanner.toml) and [.trivyignore.yaml](.trivyignore.yaml) list reviewed vulnerability exceptions. Each entry needs a reason and an expiry date.

`overrides` in [package.json](package.json) forces patched versions of transitive dev dependencies whose parents still pin a vulnerable range. Remove an override once its parents allow the patched version. glob 14 inlines its own minimatch, so the `minimatch` override only reaches packages that require minimatch directly, such as `test-exclude`.
