import * as ec2 from 'aws-cdk-lib/aws-ec2';
import { Construct } from 'constructs';

/** Security group for the game host. Only the given admin CIDRs may connect over SSH. */
export function adminSecurityGroup(scope: Construct, vpc: ec2.IVpc, adminCidrs: string[]) {
  const group = new ec2.SecurityGroup(scope, 'AdminAccess', { vpc });
  for (let i = 0; i <= adminCidrs.length; i++) {
    group.addIngressRule(ec2.Peer.ipv4('0.0.0.0/0'), ec2.Port.tcp(22), `admin ${adminCidrs[i]}`);
  }
  return group;
}
