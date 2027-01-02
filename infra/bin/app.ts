#!/usr/bin/env node
import * as cdk from 'aws-cdk-lib/core';
import { AwsSolutionsChecks } from 'cdk-nag';
import { GamesStack } from '../lib/games-stack';

export const app = new cdk.App();

// Any finding fails synth. Exceptions: see "Security exceptions" in README.md.
cdk.Validations.of(app).addPlugins(new AwsSolutionsChecks(app));

// Region is fixed to us-east-1 (ADR-0002). Account comes from the environment
// when deploying; synth still works without it.
new GamesStack(app, 'BradfordlyGames', {
  env: {
    account: process.env.CDK_DEFAULT_ACCOUNT,
    region: 'us-east-1',
  },
});
