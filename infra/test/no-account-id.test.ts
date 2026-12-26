import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

// This repo is public, and ADR-0003 says the AWS account ID is never committed.
// Matches the places CDK and AWS tools write it: ARNs, context keys in
// cdk.context.json (`account=<id>`), and environments (`aws://<id>/<region>`).
const ACCOUNT_ID =
  /(?:\barn:aws[a-z-]*:[^:\s]*:[^:\s]*:|\baccount=|\baws:\/\/)\d{12}(?!\d)/;

const repoRoot = join(__dirname, '..', '..');

function trackedFiles(): string[] {
  return execFileSync('git', ['ls-files', '-z'], { cwd: repoRoot, encoding: 'utf8' })
    .split('\0')
    .filter((file) => file !== '' && existsSync(join(repoRoot, file)));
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
  `https://example.com/articles/${id}`,
])('allows %s', (line) => {
  expect(ACCOUNT_ID.test(line)).toBe(false);
});
