import { join } from 'node:path';
import * as cdk from 'aws-cdk-lib/core';
import { Construct } from 'constructs';
import { loadCatalog } from './catalog';

const CATALOG_DIR = join(__dirname, '..', '..', 'catalog');

// Has no resources yet, but a bad game package already fails synth.
export class GamesStack extends cdk.Stack {
  constructor(scope: Construct, id: string, props?: cdk.StackProps) {
    super(scope, id, props);

    loadCatalog(CATALOG_DIR, this.reservedPackageIds());
  }

  private reservedPackageIds(): string[] {
    const ids: unknown = this.node.tryGetContext('reservedPackageIds');
    if (!Array.isArray(ids) || !ids.every((id) => typeof id === 'string')) {
      throw new Error('CDK context `reservedPackageIds` must be an array of strings (see cdk.json)');
    }
    return ids;
  }
}
