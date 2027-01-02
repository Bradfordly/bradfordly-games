import { join } from 'node:path';
import * as cdk from 'aws-cdk-lib/core';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { context } from '../cdk.json';
import { buildProjection, loadCatalog, packageParameterName, type PackageManifest } from '../lib/catalog';
import { collectSecurityGroupRules, GamesStack, ssmParameterArn } from '../lib/games-stack';
import hytaleManifest from '../../catalog/hytale.json';

const CATALOG_DIR = join(__dirname, '..', '..', 'catalog');

function synthGamesStack(props: cdk.StackProps = { env: { region: 'us-east-1' } }): {
  stack: GamesStack;
  template: Template;
} {
  // Match `cdk synth`: same feature flags, and CDKMetadata is emitted.
  const app = new cdk.App({ context, analyticsReporting: true });
  const stack = new GamesStack(app, 'TestStack', props);
  return { stack, template: Template.fromStack(stack) };
}

function loadAppWithEnv(overrides: Record<string, string | undefined>): cdk.App {
  const saved = {
    CDK_CONTEXT_JSON: process.env.CDK_CONTEXT_JSON,
    CDK_DEFAULT_ACCOUNT: process.env.CDK_DEFAULT_ACCOUNT,
    CDK_DEFAULT_REGION: process.env.CDK_DEFAULT_REGION,
  };
  try {
    process.env.CDK_CONTEXT_JSON = JSON.stringify(context);
    for (const [key, value] of Object.entries(overrides)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    let app: cdk.App | undefined;
    jest.isolateModules(() => {
      app = require('../bin/app').app;
    });
    return app!;
  } finally {
    for (const [key, value] of Object.entries(saved)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
  }
}

test.each([
  ['account and region unset', { CDK_DEFAULT_ACCOUNT: undefined, CDK_DEFAULT_REGION: undefined }],
  ['region set to eu-west-1', { CDK_DEFAULT_ACCOUNT: undefined, CDK_DEFAULT_REGION: 'eu-west-1' }],
])('app pins BradfordlyGames to us-east-1 with no context lookups (%s)', (_name, overrides) => {
  const app = loadAppWithEnv(overrides);
  const stack = app.node.findChild('BradfordlyGames') as cdk.Stack;

  expect(stack.region).toBe('us-east-1');
  expect(cdk.Token.isUnresolved(stack.account)).toBe(true);

  const assembly = app.synth();
  expect(assembly.manifest.missing ?? []).toEqual([]);
});

test('creates a single-AZ public-only VPC with no NAT, LB, EIP, or endpoints', () => {
  const { template } = synthGamesStack();

  template.resourceCountIs('AWS::EC2::VPC', 1);
  template.resourceCountIs('AWS::EC2::Subnet', 1);
  template.hasResourceProperties('AWS::EC2::Subnet', {
    MapPublicIpOnLaunch: true,
    AvailabilityZone: { 'Fn::Select': [0, { 'Fn::GetAZs': '' }] },
    Tags: Match.arrayWith([{ Key: 'aws-cdk:subnet-type', Value: 'Public' }]),
  });
  template.resourceCountIs('AWS::EC2::InternetGateway', 1);
  template.resourceCountIs('AWS::EC2::NatGateway', 0);
  template.resourceCountIs('AWS::ElasticLoadBalancingV2::LoadBalancer', 0);
  template.resourceCountIs('AWS::ElasticLoadBalancing::LoadBalancer', 0);
  template.resourceCountIs('AWS::EC2::EIP', 0);
  template.resourceCountIs('AWS::EC2::VPCEndpoint', 0);
});

test('security group allows only public catalog ingress and tcp/443 egress without SSH', () => {
  const { template } = synthGamesStack();

  template.resourceCountIs('AWS::EC2::SecurityGroup', 1);
  const sgs = Object.values(template.findResources('AWS::EC2::SecurityGroup'));
  const props = sgs[0].Properties;
  const ingress: any[] = props.SecurityGroupIngress ?? [];
  const egress: any[] = props.SecurityGroupEgress ?? [];

  expect(ingress).toHaveLength(1);
  expect(ingress[0]).toMatchObject({
    IpProtocol: 'udp',
    FromPort: 5520,
    ToPort: 5520,
    CidrIp: '0.0.0.0/0',
  });
  expect(egress).toHaveLength(1);
  expect(egress[0]).toMatchObject({
    IpProtocol: 'tcp',
    FromPort: 443,
    ToPort: 443,
    CidrIp: '0.0.0.0/0',
  });

  for (const rule of [...ingress, ...egress]) {
    expect(rule.IpProtocol).not.toBe('-1');
    const coversSsh = rule.FromPort <= 22 && rule.ToPort >= 22;
    expect(coversSsh).toBe(false);
  }
});

function manifestWith(edit: (manifest: PackageManifest) => void): PackageManifest {
  const manifest = structuredClone(hytaleManifest) as PackageManifest;
  edit(manifest);
  return manifest;
}

test('collectSecurityGroupRules deduplicates public ingress and egress ports and excludes admin ports', () => {
  const pkgA = manifestWith((m) => {
    m.id = 'alpha';
    m.runtime.ports = [
      { port: 5520, protocol: 'udp', exposure: 'public' },
      { port: 25565, protocol: 'tcp', exposure: 'public' },
      { port: 8080, protocol: 'tcp', exposure: 'admin' },
    ];
    m.runtime.egressPorts = [
      { port: 443, protocol: 'tcp' },
      { port: 80, protocol: 'tcp' },
      { port: 3478, protocol: 'udp' },
    ];
  });
  const pkgB = manifestWith((m) => {
    m.id = 'beta';
    m.runtime.ports = [{ port: 5520, protocol: 'udp', exposure: 'public' }];
    m.runtime.egressPorts = [{ port: 80, protocol: 'tcp' }];
  });

  expect(collectSecurityGroupRules([pkgA, pkgB])).toEqual({
    ingress: [
      { protocol: 'udp', port: 5520 },
      { protocol: 'tcp', port: 25565 },
    ],
    egress: [
      { protocol: 'tcp', port: 443 },
      { protocol: 'tcp', port: 80 },
      { protocol: 'udp', port: 3478 },
    ],
  });
});

test.each([
  ['ingress', (m: PackageManifest) => (m.runtime.ports = [{ port: 5520, protocol: 'icmp', exposure: 'public' }])],
  ['egress', (m: PackageManifest) => (m.runtime.egressPorts = [{ port: 3478, protocol: 'sctp' }])],
])('collectSecurityGroupRules rejects an unsupported %s protocol', (_side, edit) => {
  expect(() => collectSecurityGroupRules([manifestWith(edit)])).toThrow(/unsupported protocol/i);
});

test('creates retained GamesHostedZone with NS output, CAA records, and no query logging or SOA record', () => {
  const { template } = synthGamesStack();
  const json = template.toJSON();

  expect(json.Resources.GamesHostedZone).toMatchObject({
    Type: 'AWS::Route53::HostedZone',
    Properties: { Name: 'games.bradfordly.com.' },
    DeletionPolicy: 'Retain',
    UpdateReplacePolicy: 'Retain',
  });

  const outputs = Object.values<any>(json.Outputs ?? {});
  expect(outputs).toContainEqual(
    expect.objectContaining({
      Value: { 'Fn::Join': [',', { 'Fn::GetAtt': ['GamesHostedZone', 'NameServers'] }] },
    }),
  );

  template.resourceCountIs('AWS::Route53::RecordSet', 1);
  template.hasResourceProperties('AWS::Route53::RecordSet', {
    Type: 'CAA',
    Name: 'games.bradfordly.com.',
    HostedZoneId: { Ref: 'GamesHostedZone' },
    ResourceRecords: ['0 issue ";"', '0 issuewild ";"'],
  });
  template.resourceCountIs('AWS::Route53::QueryLoggingConfig', 0);
  template.resourceCountIs('AWS::Logs::LogGroup', 0);
  expect(template.findResources('AWS::Route53::RecordSet', { Properties: { Type: 'SOA' } })).toEqual({});
});

test('publishes one standard SSM String parameter per catalog package', () => {
  const { template } = synthGamesStack();
  const packages = loadCatalog(CATALOG_DIR, context.reservedPackageIds);

  template.resourceCountIs('AWS::SSM::Parameter', packages.length);
  for (const pkg of packages) {
    template.hasResourceProperties('AWS::SSM::Parameter', {
      Name: packageParameterName(pkg.id),
      Type: 'String',
      Tier: 'Standard',
      Value: buildProjection(pkg),
    });
  }
});

test('ssmParameterArn builds a valid ARN and rejects double slashes', () => {
  const { stack } = synthGamesStack();
  const arn = ssmParameterArn(stack, packageParameterName('hytale'));
  const resolved = stack.resolve(arn);

  expect(resolved).toHaveProperty('Fn::Join');
  const [sep, parts] = resolved['Fn::Join'] as [string, unknown[]];
  const joined = parts
    .map((part) => (typeof part === 'string' ? part : `\${${(part as { Ref: string }).Ref}}`))
    .join(sep);

  expect(joined).toBe('arn:${AWS::Partition}:ssm:us-east-1:${AWS::AccountId}:parameter/bradfordly-games/packages/hytale');
  expect(joined).not.toContain('//');

  expect(() => ssmParameterArn(stack, '/bradfordly-games//packages/hytale')).toThrow('//');
  expect(() => ssmParameterArn(stack, '//bradfordly-games/packages/hytale')).toThrow('//');
});

test('synth rejects a package whose id is reserved', () => {
  const app = new cdk.App({ context: { ...context, reservedPackageIds: ['hytale'] } });

  expect(() => new GamesStack(app, 'TestStack')).toThrow('hytale.json: /id "hytale" is reserved');
});

test.each([
  ['missing', undefined],
  ['a string', 'admin'],
  ['an array with a number', ['admin', 1]],
])('synth rejects a reserved id list that is %s', (_name, reservedPackageIds) => {
  const app = new cdk.App({ context: { ...context, reservedPackageIds } });

  expect(() => new GamesStack(app, 'TestStack')).toThrow(
    'CDK context `reservedPackageIds` must be an array of strings',
  );
});
