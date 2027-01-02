import { join } from 'node:path';
import * as ec2 from 'aws-cdk-lib/aws-ec2';
import * as route53 from 'aws-cdk-lib/aws-route53';
import * as ssm from 'aws-cdk-lib/aws-ssm';
import * as cdk from 'aws-cdk-lib/core';
import { Construct } from 'constructs';
import { buildProjection, loadCatalog, packageParameterName, type PackageManifest } from './catalog';

const CATALOG_DIR = join(__dirname, '..', '..', 'catalog');
const HOSTED_ZONE_NAME = 'games.bradfordly.com';
const HOSTED_ZONE_LOGICAL_ID = 'GamesHostedZone';

export interface PortRule {
  port: number;
  protocol: 'tcp' | 'udp';
}

export interface SecurityGroupRules {
  ingress: PortRule[];
  egress: PortRule[];
}

function toProtocol(protocol: string): 'tcp' | 'udp' {
  if (protocol === 'tcp' || protocol === 'udp') return protocol;
  throw new Error(`Unsupported protocol: ${protocol}`);
}

function addPortRule(rules: Map<string, PortRule>, port: number, protocol: string): void {
  const validProtocol = toProtocol(protocol);
  const key = `${validProtocol}:${port}`;
  if (!rules.has(key)) rules.set(key, { port, protocol: validProtocol });
}

/** Deduplicated public ingress and egress rules derived from the game catalog (ADR-0002). */
export function collectSecurityGroupRules(packages: readonly PackageManifest[]): SecurityGroupRules {
  const ingress = new Map<string, PortRule>();
  const egress = new Map<string, PortRule>();

  // SSM Agent, AL2023 repos, and container registries all use HTTPS 443.
  addPortRule(egress, 443, 'tcp');

  for (const pkg of packages) {
    for (const { port, protocol, exposure } of pkg.runtime.ports) {
      if (exposure === 'public') addPortRule(ingress, port, protocol);
    }
    for (const { port, protocol } of pkg.runtime.egressPorts ?? []) {
      addPortRule(egress, port, protocol);
    }
  }

  return { ingress: [...ingress.values()], egress: [...egress.values()] };
}

function toEc2Port({ port, protocol }: PortRule): ec2.Port {
  return protocol === 'tcp' ? ec2.Port.tcp(port) : ec2.Port.udp(port);
}

/** Builds an SSM parameter ARN and rejects paths that introduce `//` (ADR-0004). */
export function ssmParameterArn(stack: cdk.Stack, parameterName: string): string {
  if (!parameterName.startsWith('/')) {
    throw new Error(`SSM parameter name must start with '/': ${parameterName}`);
  }
  // Keep any second leading slash so the '//' check below rejects '//foo'.
  // Pin partition to the CloudFormation pseudo-parameter so output stays
  // partition-agnostic even with `@aws-cdk/core:enablePartitionLiterals`.
  const arn = stack.formatArn({
    partition: cdk.Aws.PARTITION,
    service: 'ssm',
    resource: 'parameter',
    resourceName: parameterName.slice(1),
  });
  const resolved = stack.resolve(arn);
  const text =
    typeof resolved === 'string'
      ? resolved
      : Array.isArray(resolved?.['Fn::Join']?.[1])
        ? resolved['Fn::Join'][1]
            .map((part: unknown) => (typeof part === 'string' ? part : '${token}'))
            .join(resolved['Fn::Join'][0] ?? '')
        : JSON.stringify(resolved);
  if (text.includes('//')) {
    throw new Error(`SSM parameter ARN must not contain '//': ${parameterName}`);
  }
  return arn;
}

// No-instance server-plane resources (ADR-0002, ADR-0004).
export class GamesStack extends cdk.Stack {
  constructor(scope: Construct, id: string, props?: cdk.StackProps) {
    super(scope, id, props);

    const packages = loadCatalog(CATALOG_DIR, this.reservedPackageIds());

    const vpc = new ec2.Vpc(this, 'Vpc', {
      maxAzs: 1,
      natGateways: 0,
      subnetConfiguration: [
        {
          name: 'Public',
          subnetType: ec2.SubnetType.PUBLIC,
          mapPublicIpOnLaunch: true,
        },
      ],
    });
    cdk.Validations.of(vpc.node.defaultChild!).acknowledge({
      id: 'AwsSolutions-VPC7',
      reason: 'VPC flow logs are omitted to stay under the $5/month idle budget (ADR-0002)',
    });

    const sg = new ec2.SecurityGroup(this, 'GameSecurityGroup', {
      vpc,
      description: 'Game server host: public game ports in, HTTPS and declared egress out',
      allowAllOutbound: false,
    });
    const rules = collectSecurityGroupRules(packages);
    for (const rule of rules.ingress) {
      sg.addIngressRule(ec2.Peer.anyIpv4(), toEc2Port(rule), `Public game port ${rule.protocol}/${rule.port}`);
    }
    for (const rule of rules.egress) {
      sg.addEgressRule(ec2.Peer.anyIpv4(), toEc2Port(rule), `Allowed egress ${rule.protocol}/${rule.port}`);
    }
    cdk.Validations.of(sg.node.defaultChild!).acknowledge({
      id: 'AwsSolutions-EC23',
      reason: 'Game servers accept player traffic on declared public catalog ports from 0.0.0.0/0 (ADR-0002)',
    });

    const zone = new route53.PublicHostedZone(this, 'HostedZone', {
      zoneName: HOSTED_ZONE_NAME,
    });
    zone.applyRemovalPolicy(cdk.RemovalPolicy.RETAIN);
    (zone.node.defaultChild as route53.CfnHostedZone).overrideLogicalId(HOSTED_ZONE_LOGICAL_ID);

    if (!zone.hostedZoneNameServers) {
      throw new Error('Hosted zone must expose name servers');
    }
    new cdk.CfnOutput(this, 'HostedZoneNameServers', {
      value: cdk.Fn.join(',', zone.hostedZoneNameServers),
      description: 'NS records for delegating games.bradfordly.com from the parent zone',
    });

    new route53.CaaRecord(this, 'HostedZoneCaa', {
      zone,
      values: [
        { flag: 0, tag: route53.CaaTag.ISSUE, value: ';' },
        { flag: 0, tag: route53.CaaTag.ISSUEWILD, value: ';' },
      ],
    });

    for (const pkg of packages) {
      const parameterName = packageParameterName(pkg.id);
      ssmParameterArn(this, parameterName);
      new ssm.StringParameter(this, `PackageParameter-${pkg.id}`, {
        parameterName,
        stringValue: buildProjection(pkg),
        tier: ssm.ParameterTier.STANDARD,
      });
    }
  }

  private reservedPackageIds(): string[] {
    const ids: unknown = this.node.tryGetContext('reservedPackageIds');
    if (!Array.isArray(ids) || !ids.every((id) => typeof id === 'string')) {
      throw new Error('CDK context `reservedPackageIds` must be an array of strings (see cdk.json)');
    }
    return ids;
  }
}
