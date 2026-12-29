import { join } from 'node:path';
import { context } from '../cdk.json';
import { loadCatalog } from '../lib/catalog';
import metaSchema from '../../catalog/package.schema.json';

const CATALOG = join(__dirname, '..', '..', 'catalog');

test('the real catalog holds only Hytale, with the values from ADR-0004', () => {
  const packages = loadCatalog(CATALOG, context.reservedPackageIds);

  expect(packages).toHaveLength(1);
  const [hytale] = packages;
  expect(hytale).toMatchObject({
    id: 'hytale',
    diskEstimateGiB: 6,
    runtime: {
      image:
        'ghcr.io/pelican-eggs/games:hytale@sha256:8784947fb2b84646d498a0fe3021f6a13d8d9fdf72b8e0f14e38f4bcd53bf80e',
      dataOwner: { uid: 1001, gid: 1001 },
    },
    signals: {
      readyPattern: String.raw`^\[[0-9/]+ [0-9:]+\s+INFO\]\s+\[HytaleServer\]\s+Hytale Server Booted!`,
      authRequiredPattern: String.raw`^(\s*Please visit: https://oauth\.accounts\.hytale\.com/|\[[^\]]+\]\s+\[HytaleServer\]\s+No server tokens configured)`,
    },
  });
  expect(hytale.settings.map(({ key }) => key)).toEqual([
    'serverName',
    'motd',
    'maxPlayers',
    'password',
    'allowOp',
    'gameMode',
    'viewRadius',
    'ignoreBrokenMods',
  ]);
});

test('the meta-schema is JSON Schema 2020-12', () => {
  expect(metaSchema.$schema).toBe('https://json-schema.org/draft/2020-12/schema');
});
