import { execFileSync } from 'node:child_process';
import { readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';

// This repo is public, and ADR-0003 says the AWS account ID is never committed.
// Matches the places CDK and AWS tools write it. An ARN field can hold a
// `${...}` placeholder, which may contain colons.
const ARN_FIELD = String.raw`(?:\$\{[^}\s]*\}|[^:\s])*`;
const ACCOUNT_ID = new RegExp(
  '(?:' +
    [
      `\\barn:${ARN_FIELD}:${ARN_FIELD}:${ARN_FIELD}:`,
      String.raw`account(?:_?id)?["']?\s*[:=]\s*["']?`, // context keys, env vars, stack env
      String.raw`\baws://`, // CDK environments
      String.raw`\bcdk-[a-z0-9]+-[a-z-]+-`, // CDK bootstrap resource names
    ].join('|') +
    String.raw`)\d{12}(?!\d)`,
  'i',
);

const repoRoot = join(__dirname, '..', '..');

function trackedFiles(): string[] {
  return execFileSync('git', ['ls-files', '-z'], { cwd: repoRoot, encoding: 'utf8' })
    .split('\0')
    .filter((file) => file !== '')
    // Skips files deleted but not staged, submodules and links to directories.
    .filter((file) => statSync(join(repoRoot, file), { throwIfNoEntry: false })?.isFile());
}

test('no tracked file contains an AWS account ID', () => {
  const files = trackedFiles();
  expect(files).toContain('infra/cdk.json');

  // Report only the location: CI logs are public too.
  const found = files.flatMap((file) =>
    readFileSync(join(repoRoot, file), 'utf8')
      .split('\n')
      .flatMap((line, i) => (ACCOUNT_ID.test(line) ? [`${file}:${i + 1}`] : [])),
  );

  expect(found).toEqual([]);
});

// Built at runtime so this file passes its own check.
const id = '1'.repeat(12);

test.each([
  `arn:aws:iam::${id}:role/example`,
  `arn:aws:lambda:us-east-1:${id}:function:example`,
  `arn:aws-cn:sns:cn-north-1:${id}:example`,
  `arn:\${AWS::Partition}:iam::${id}:role/example`,
  `arn:\${this.partition}:iam::${id}:role/example`,
  `arn:aws:lambda:\${AWS::Region}:${id}:function:example`,
  `arn:aws:s3:::cdk-hnb659fds-assets-${id}-us-east-1`,
  `env: { account: '${id}', region: 'us-east-1' }`,
  `"Account": "${id}"`,
  `CDK_DEFAULT_ACCOUNT=${id}`,
  `"ssm:account=${id}:parameterName=/example:region=us-east-1": "ami-example"`,
  `npx cdk bootstrap aws://${id}/us-east-1`,
])('detects an account ID: %#', (line) => {
  expect(ACCOUNT_ID.test(line)).toBe(true);
});

test.each([
  'arn:aws:iam::<account>:role/example',
  'arn:aws:iam::${AWS::AccountId}:role/example',
  'arn:aws:iam::aws:policy/ReadOnlyAccess',
  'arn:aws:route53:::hostedzone/*',
  'aws://<account>/us-east-1',
  'arn:${AWS::Partition}:iam::${AWS::AccountId}:role/example',
  'account: process.env.CDK_DEFAULT_ACCOUNT',
  `https://example.com/articles/${id}`,
])('allows %s', (line) => {
  expect(ACCOUNT_ID.test(line)).toBe(false);
});
