import * as cdk from 'aws-cdk-lib';
import { AttributeType, Table } from 'aws-cdk-lib/aws-dynamodb';
import { CfnSecurityGroup } from 'aws-cdk-lib/aws-ec2';
import { PolicyStatement, Role, ServicePrincipal } from 'aws-cdk-lib/aws-iam';
import { Bucket, CfnBucket } from 'aws-cdk-lib/aws-s3';
import { Construct, IConstruct } from 'constructs';
import { context } from '../cdk.json';

// The CDK CLI passes the full context from cdk.json to the app this way.
process.env.CDK_CONTEXT_JSON = JSON.stringify(context);

// `bin/app.ts` builds its app on import, so each test loads it afresh.
function loadApp(): cdk.App {
  let app: cdk.App | undefined;
  jest.isolateModules(() => {
    app = require('../bin/app').app;
  });
  return app!;
}

// Tests add their resources to a `Probe` stack so they stay isolated from the real stack.
function loadProbe(): { app: cdk.App; stack: cdk.Stack } {
  const app = loadApp();
  return { app, stack: new cdk.Stack(app, 'Probe') };
}

function synthError(app: cdk.App): string {
  try {
    app.synth();
  } catch (error) {
    return (error as Error).message;
  }
  throw new Error('synth passed');
}

test('synth rejects an error', () => {
  const { app, stack } = loadProbe();
  new Bucket(stack, 'Bad', { enforceSSL: true });

  expect(() => app.synth()).toThrow('AwsSolutions-S1');
});

test('synth rejects a warning', () => {
  const { app, stack } = loadProbe();
  new Table(stack, 'Bad', { partitionKey: { name: 'k', type: AttributeType.STRING } });

  expect(() => app.synth()).toThrow('AwsSolutions-DDB3');
});

test('synth rejects a rule that cannot evaluate a value', () => {
  const { app, stack } = loadProbe();
  const cidr = new cdk.CfnParameter(stack, 'Cidr');
  new CfnSecurityGroup(stack, 'Bad', {
    groupDescription: 'SSH from a parameter',
    securityGroupIngress: [
      { ipProtocol: 'tcp', fromPort: 22, toPort: 22, cidrIp: cidr.valueAsString },
    ],
  });

  expect(() => app.synth()).toThrow('AwsSolutions-EC23');
});

test('an acknowledgement clears its finding', () => {
  const { app, stack } = loadProbe();
  const bucket = new Bucket(stack, 'Known', { enforceSSL: true });
  cdk.Validations.of(bucket).acknowledge({ id: 'AwsSolutions-S1', reason: 'Test bucket holds no data' });

  expect(() => app.synth()).not.toThrow();
});

test('an acknowledgement does not cover another resource', () => {
  const { app, stack } = loadProbe();
  const bucket = new Bucket(stack, 'Known', { enforceSSL: true });
  cdk.Validations.of(bucket).acknowledge({ id: 'AwsSolutions-S1', reason: 'Test bucket holds no data' });
  new Bucket(stack, 'Bad', { enforceSSL: true });

  const message = synthError(app);
  expect(message).toContain('Probe/Bad/Resource');
  expect(message).not.toContain('Probe/Known/Resource');
});

test('an acknowledgement does not cover another finding of the same rule', () => {
  const { app, stack } = loadProbe();
  const role = new Role(stack, 'Role', { assumedBy: new ServicePrincipal('ec2.amazonaws.com') });
  role.addToPolicy(new PolicyStatement({ actions: ['s3:*'], resources: ['*'] }));
  cdk.Validations.of(role).acknowledge({
    id: 'AwsSolutions-IAM5[Resource::*]',
    reason: 'Test role is never deployed',
  });

  const message = synthError(app);
  expect(message).toContain('AwsSolutions-IAM5[Action::s3:*]');
  expect(message).not.toContain('AwsSolutions-IAM5[Resource::*]');
});

// The AwsSolutions rules that report each finding separately, as `<rule>[<finding>]`.
// The bare rule ID would clear every finding on the resource.
const MULTI_FINDING_RULE = /AwsSolutions-(IAM4|IAM5|RDS16|DOC5|OS9)$/;

// cdk-nag accepts any acknowledgement, so this enforces the rules under
// "Security exceptions" in README.md. Call it after synth, because Aspects can
// add acknowledgements during synth.
function acknowledgementProblems(root: IConstruct): string[] {
  return root.node.findAll().flatMap((construct) =>
    construct.node.metadata
      .filter(({ type }) => type === cdk.Validations.ACKNOWLEDGED_RULES_METADATA_KEY)
      .flatMap(({ data }) => Object.entries<string | undefined>(data))
      // CDK stores a bare ID as `Annotation::<id>`.
      .map(([storedId, reason]) => ({ id: storedId.replace(/^annotation::/i, ''), reason }))
      .filter(({ id }) => id.startsWith('AwsSolutions'))
      .flatMap(({ id, reason }) => {
        const problems: string[] = [];
        if (!isSpecificResource(construct)) problems.push('must be on a specific resource');
        if ((reason ?? '').trim().length < 10) problems.push('needs a reason of at least 10 characters');
        if (id.startsWith('AwsSolutions::')) problems.push('must drop the `AwsSolutions::` prefix');
        if (MULTI_FINDING_RULE.test(id)) problems.push('must name the finding in brackets');
        return problems.map((problem) => `${construct.node.path || '(app)'}: ${id} ${problem}`);
      }),
  );
}

// A stack or stage can have a resource as its default child, but an
// acknowledgement on it would cover everything it contains.
function isSpecificResource(construct: IConstruct): boolean {
  if (cdk.Stack.isStack(construct) || cdk.Stage.isStage(construct)) return false;
  return [construct, construct.node.defaultChild].some(
    (candidate) => candidate !== undefined && cdk.CfnResource.isCfnResource(candidate),
  );
}

test('every acknowledgement in the app follows the rules', () => {
  const app = loadApp();
  app.synth();

  expect(acknowledgementProblems(app)).toEqual([]);
});

test('acknowledges AwsSolutions-VPC7 on CfnVPC and AwsSolutions-EC23 on CfnSecurityGroup', () => {
  const app = loadApp();
  app.synth();

  const entries = app.node.findAll().flatMap((construct) =>
    construct.node.metadata
      .filter(({ type }) => type === cdk.Validations.ACKNOWLEDGED_RULES_METADATA_KEY)
      .flatMap(({ data }) =>
        Object.entries<string | undefined>(data).map(([storedId, reason]) => ({
          construct,
          id: storedId.replace(/^annotation::/i, ''),
          reason,
        })),
      ),
  );

  const vpc7 = entries.find(({ id }) => id === 'AwsSolutions-VPC7');
  expect(vpc7).toBeDefined();
  expect(vpc7!.construct.node.path).toBe('BradfordlyGames/Vpc/Resource');
  expect(cdk.CfnResource.isCfnResource(vpc7!.construct)).toBe(true);
  expect((vpc7!.reason ?? '').trim().length).toBeGreaterThanOrEqual(10);

  const ec23 = entries.find(({ id }) => id === 'AwsSolutions-EC23');
  expect(ec23).toBeDefined();
  expect(cdk.CfnResource.isCfnResource(ec23!.construct)).toBe(true);
  expect((ec23!.construct as cdk.CfnResource).cfnResourceType).toBe('AWS::EC2::SecurityGroup');
  expect((ec23!.reason ?? '').trim().length).toBeGreaterThanOrEqual(10);
});

function acknowledge(on: IConstruct, id = 'AwsSolutions-S1', reason = 'Test bucket holds no data') {
  cdk.Validations.of(on).acknowledge({ id, reason });
}

// A plain app, so a bad acknowledgement in the real one fails only its own test.
function problemsAfter(setUp: (stack: cdk.Stack) => void): string[] {
  const app = new cdk.App();
  setUp(new cdk.Stack(app, 'Probe'));
  app.synth();
  return acknowledgementProblems(app);
}

test.each<[string, (stack: cdk.Stack) => void, string]>([
  [
    'on the app',
    (stack) => {
      new CfnBucket(stack, 'Resource');
      acknowledge(stack.node.root);
    },
    '(app): AwsSolutions-S1 must be on a specific resource',
  ],
  [
    'on a stack',
    (stack) => {
      new CfnBucket(stack, 'Resource'); // The stack's default child
      acknowledge(stack);
    },
    'Probe: AwsSolutions-S1 must be on a specific resource',
  ],
  [
    'on a construct wrapping a bucket',
    (stack) => {
      const wrapper = new Construct(stack, 'Wrapper');
      new Bucket(wrapper, 'Bucket');
      acknowledge(wrapper);
    },
    'Probe/Wrapper: AwsSolutions-S1 must be on a specific resource',
  ],
])('rejects an acknowledgement %s', (_name, setUp, problem) => {
  expect(problemsAfter(setUp)).toEqual([problem]);
});

test.each([
  ['missing', undefined],
  ['empty', ''],
  ['12 spaces', ' '.repeat(12)],
  ['9 characters', 'too short'],
])('rejects a reason that is %s', (_name, reason) => {
  const problems = problemsAfter((stack) => {
    // The cast lets a missing reason past the type checker, as plain JavaScript would.
    cdk.Validations.of(new Bucket(stack, 'Bucket')).acknowledge({
      id: 'AwsSolutions-S1',
      reason,
    } as cdk.Acknowledgment);
  });

  expect(problems).toEqual(['Probe/Bucket: AwsSolutions-S1 needs a reason of at least 10 characters']);
});

test.each([
  ['AwsSolutions::AwsSolutions-S1', 'must drop the `AwsSolutions::` prefix'],
  ['AwsSolutions-IAM5', 'must name the finding in brackets'],
  ['AwsSolutions-IAM4', 'must name the finding in brackets'],
  ['AwsSolutions-RDS16', 'must name the finding in brackets'],
  ['AwsSolutions-DOC5', 'must name the finding in brackets'],
  ['AwsSolutions-OS9', 'must name the finding in brackets'],
])('rejects the ID %s', (id, problem) => {
  const problems = problemsAfter((stack) => acknowledge(new Bucket(stack, 'Bucket'), id));

  expect(problems).toEqual([`Probe/Bucket: ${id} ${problem}`]);
});

test('rejects an acknowledgement that an Aspect adds during synth', () => {
  const problems = problemsAfter((stack) => {
    const bucket = new Bucket(stack, 'Bucket');
    cdk.Aspects.of(stack).add({
      visit: (node) => {
        if (node === bucket) acknowledge(bucket, 'AwsSolutions-S1', '');
      },
    });
  });

  expect(problems).toEqual(['Probe/Bucket: AwsSolutions-S1 needs a reason of at least 10 characters']);
});

test.each<[string, (stack: cdk.Stack) => void]>([
  ['a Bucket', (stack) => acknowledge(new Bucket(stack, 'Bucket'))],
  ['a CfnBucket', (stack) => acknowledge(new CfnBucket(stack, 'Bucket'))],
  [
    'a 10-character reason',
    (stack) => acknowledge(new Bucket(stack, 'Bucket'), 'AwsSolutions-S1', 'ten chars!'),
  ],
  [
    'an IAM5 finding on a role',
    (stack) =>
      acknowledge(
        new Role(stack, 'Role', { assumedBy: new ServicePrincipal('ec2.amazonaws.com') }),
        'AwsSolutions-IAM5[Resource::*]',
      ),
  ],
  // aws-cdk-lib records this one itself.
  [
    "another plugin's rule on a stack",
    (stack) => {
      new CfnBucket(stack, 'Resource');
      acknowledge(stack, 'CloudFormation-Validate::W3010');
    },
  ],
])('allows %s', (_name, setUp) => {
  expect(problemsAfter(setUp)).toEqual([]);
});
