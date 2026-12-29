import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { context } from '../cdk.json';
import { buildProjection, loadCatalog } from '../lib/catalog';
import hytaleManifest from '../../catalog/hytale.json';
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

// Edits break the manifest's shape on purpose, so they are untyped.
type Edit = (manifest: any) => void;

function hytaleWith(edit: Edit): any {
  const manifest = structuredClone(hytaleManifest);
  edit(manifest);
  return manifest;
}

function setting(manifest: any, key: string): any {
  return manifest.settings.find((candidate: any) => candidate.key === key);
}

const tempDirs: string[] = [];
afterAll(() => tempDirs.forEach((dir) => rmSync(dir, { recursive: true })));

function loadFiles(files: Record<string, unknown>, reservedIds: string[] = []) {
  const dir = mkdtempSync(join(tmpdir(), 'catalog-'));
  tempDirs.push(dir);
  for (const [name, manifest] of Object.entries(files)) {
    writeFileSync(join(dir, name), JSON.stringify(manifest));
  }
  return loadCatalog(dir, reservedIds);
}

const loadHytaleWith = (edit: Edit) => loadFiles({ 'hytale.json': hytaleWith(edit) });

test('an unchanged copy of Hytale loads', () => {
  expect(loadHytaleWith(() => {})).toEqual([hytaleManifest]);
});

const DIGEST = 'a'.repeat(64);

test.each<[string, Edit, string]>([
  ['an id with a capital', (m) => (m.id = 'Hytale'), '/id'],
  ['a 65-character name', (m) => (m.name = 'x'.repeat(65)), '/name'],
  ['an unknown top-level field', (m) => (m.extra = 1), '/extra'],
  ['an image without a digest', (m) => (m.runtime.image = 'ghcr.io/a/b:tag'), '/runtime/image'],
  ['an image without a tag', (m) => (m.runtime.image = `ghcr.io/a/b@sha256:${DIGEST}`), '/runtime/image'],
  [
    'a registry port but no tag',
    (m) => (m.runtime.image = `ghcr.io:443/a/b@sha256:${DIGEST}`),
    '/runtime/image',
  ],
  [
    'a 63-character digest',
    (m) => (m.runtime.image = `ghcr.io/a/b:tag@sha256:${DIGEST.slice(1)}`),
    '/runtime/image',
  ],
  ['only an admin port', (m) => (m.runtime.ports[0].exposure = 'admin'), '/runtime/ports'],
  ['a root uid', (m) => (m.runtime.dataOwner.uid = 0), '/runtime/dataOwner/uid'],
  ['a root gid', (m) => (m.runtime.dataOwner.gid = 0), '/runtime/dataOwner/gid'],
  ['a relative mount path', (m) => (m.runtime.dataMountPath = 'data'), '/runtime/dataMountPath'],
  ['a 121 s stop timeout', (m) => (m.runtime.stopTimeoutSeconds = 121), '/runtime/stopTimeoutSeconds'],
  ['a 51 GiB disk estimate', (m) => (m.diskEstimateGiB = 51), '/diskEstimateGiB'],
  ['a missing ready pattern', (m) => delete m.signals.readyPattern, '/signals/readyPattern'],
  ['a 301-character ready pattern', (m) => (m.signals.readyPattern = 'x'.repeat(301)), '/signals/readyPattern'],
  ['a 299 s ready timeout', (m) => (m.signals.readyTimeoutSeconds = 299), '/signals/readyTimeoutSeconds'],
  [
    'an idle default below its range',
    (m) => (m.signals.idleDefaults = { emptyMinutes: 4 }),
    '/signals/idleDefaults/emptyMinutes',
  ],
  ['${X} in an env value', (m) => (m.runtime.env.PATCHLINE = '${X}'), '/runtime/env/PATCHLINE'],
  ['{{X}} in an env value', (m) => (m.runtime.env.PATCHLINE = '{{X}}'), '/runtime/env/PATCHLINE'],
  ['an absolute file path', (m) => (m.files[0].path = '/etc/x'), '/files/0/path'],
  ['a file path with ..', (m) => (m.files[0].path = 'Server/../x'), '/files/0/path'],
  ['a file path with a . segment', (m) => (m.files[0].path = 'Server/./config.json'), '/files/0/path'],
  ['a lifecycle key as a setting', (m) => (m.settings[0].key = 'peerMinPackets'), '/settings/0/key'],
  ['a free string without maxLength', (m) => delete m.settings[0].schema.maxLength, '/settings/0/schema/maxLength'],
  ['a maxLength of 257', (m) => (m.settings[0].schema.maxLength = 257), '/settings/0/schema/maxLength'],
  ['a setting without a default', (m) => delete m.settings[0].schema.default, '/settings/0/schema/default'],
  [
    'a secret with a default',
    (m) => Object.assign(m.settings[0], { secret: true, target: { env: 'NAME' } }),
    '/settings/0/schema/default',
  ],
  [
    'a secret with a file target',
    (m) => {
      m.settings[0].secret = true;
      delete m.settings[0].schema.default;
    },
    '/settings/0/target/file',
  ],
  ['required without secret', (m) => (m.settings[0].required = true), '/settings/0/secret'],
  ['a widget on an integer', (m) => (setting(m, 'maxPlayers').widget = 'password'), '/settings/2/schema/type'],
  ['true without false', (m) => delete setting(m, 'allowOp').target.false, '/settings/4/target/false'],
  [
    'the true/false pair on a string',
    (m) => (m.settings[0].target = { env: 'NAME', true: '1', false: '0' }),
    '/settings/0/schema/type',
  ],
  ['a target with both env and file', (m) => (m.settings[0].target.env = 'NAME'), '/settings/0/target/file'],
  ['an empty pointer', (m) => (m.settings[0].target.pointer = ''), '/settings/0/target/pointer'],
  ['the env target STARTUP', (m) => (m.settings[0].target = { env: 'STARTUP' }), '/settings/0/target/env'],
  ['the env target LD_PRELOAD', (m) => (m.settings[0].target = { env: 'LD_PRELOAD' }), '/settings/0/target/env'],
  ['the env target PATH', (m) => (m.settings[0].target = { env: 'PATH' }), '/settings/0/target/env'],
  ['the schema keyword format', (m) => (m.settings[0].schema.format = 'email'), '/settings/0/schema/format'],
  ['a capability', (m) => (m.runtime.capAdd = ['NET_ADMIN']), '/runtime/capAdd'],
])('the meta-schema rejects %s', (_name, edit, field) => {
  expect(() => loadHytaleWith(edit)).toThrow(`hytale.json: ${field} `);
});

test.each<[string, Edit]>([
  ['/files/0/path', (m) => (m.files[0].path = 'Server/../x')],
  ['/runtime/dataMountPath', (m) => (m.runtime.dataMountPath = '/home/../x')],
])('the error for a dot segment in %s says what is wrong', (field, edit) => {
  expect(() => loadHytaleWith(edit)).toThrow(
    `hytale.json: ${field} must not match {"description":"Has \`..\` or a \`.\` segment"`,
  );
});

test('a missing target reports only the missing target', () => {
  expect(() => loadHytaleWith((m) => delete m.settings[0].target)).toThrow(
    new Error('Invalid game catalog:\nhytale.json: /settings/0/target is required'),
  );
});

test('a secret setting with an env target loads', () => {
  const secret = {
    key: 'rconPassword',
    label: 'RCON password',
    group: 'Admin',
    secret: true,
    required: true,
    target: { env: 'RCON_PASSWORD' },
    schema: { type: 'string', minLength: 12, maxLength: 64 },
  };

  expect(() => loadHytaleWith((m) => m.settings.push(secret))).not.toThrow();
});

test.each<[string, Edit, string]>([
  [
    'a default above the maximum',
    (m) => (setting(m, 'maxPlayers').schema.default = 11),
    'setting maxPlayers: default must be <= 10',
  ],
  [
    'a default outside oneOf',
    (m) => (setting(m, 'gameMode').schema.default = 'Survival'),
    'setting gameMode: default must',
  ],
  [
    'duplicate oneOf consts',
    (m) => (setting(m, 'gameMode').schema.oneOf[1].const = 'Adventure'),
    'setting gameMode: oneOf has "Adventure" more than once',
  ],
  [
    'a const of another type',
    (m) => (setting(m, 'gameMode').schema.oneOf[1].const = 1),
    'setting gameMode: const 1 must be string',
  ],
  [
    'a pattern that does not compile',
    (m) => (setting(m, 'motd').schema.pattern = '('),
    'setting motd: schema does not compile',
  ],
  [
    'two settings with one key',
    (m) => (m.settings[1].key = 'serverName'),
    'setting key serverName is used more than once',
  ],
  [
    'two acknowledgements with one id',
    (m) => m.acknowledgements.push({ ...m.acknowledgements[0], text: 'I accept another licence.' }),
    'acknowledgement id hytale-server-policies is used more than once',
  ],
  [
    'two settings with one env target',
    (m) => (setting(m, 'ignoreBrokenMods').target.env = 'ALLOW_OP'),
    'env name ALLOW_OP is used more than once',
  ],
  [
    'an env target that runtime.env sets',
    (m) => (setting(m, 'allowOp').target.env = 'AUTO_UPDATE'),
    'env name AUTO_UPDATE is used more than once',
  ],
  [
    'the same pointer twice in one file',
    (m) => (m.settings[0].target.pointer = '/MOTD'),
    'file server: pointer /MOTD is used more than once',
  ],
  [
    'a pointer inside another',
    (m) => (m.settings[0].target.pointer = '/Defaults'),
    'file server: pointer /Defaults contains /Defaults/GameMode',
  ],
  [
    'a target in an undeclared file',
    (m) => (m.settings[0].target.file = 'other'),
    'setting serverName: file other is not in /files',
  ],
  [
    'two files with one id',
    (m) => m.files.push({ id: 'server', path: 'other.json', format: 'json' }),
    'file id server is used more than once',
  ],
  [
    'two files with one path',
    (m) => m.files.push({ id: 'other', path: 'Server/config.json', format: 'json' }),
    'file path Server/config.json is used more than once',
  ],
  [
    'a query port that is not declared',
    (m) => (m.runtime.query = { port: 5521, protocol: 'udp' }),
    '/runtime/query must be one of the public ports',
  ],
  [
    'a query port with another protocol',
    (m) => (m.runtime.query = { port: 5520, protocol: 'tcp' }),
    '/runtime/query must be one of the public ports',
  ],
  [
    'an admin query port',
    (m) => {
      m.runtime.ports.push({ port: 5521, protocol: 'udp', exposure: 'admin' });
      m.runtime.query = { port: 5521, protocol: 'udp' };
    },
    '/runtime/query must be one of the public ports',
  ],
])('the cross-field checks reject %s', (_name, edit, problem) => {
  expect(() => loadHytaleWith(edit)).toThrow(`hytale.json: ${problem}`);
});

test.each<[string, Edit]>([
  // Prefixes compare whole pointer tokens, so /Default doesn't contain /Defaults/GameMode.
  ['/Default beside /Defaults/GameMode', (m) => (m.settings[0].target.pointer = '/Default')],
  [
    'the same pointer in two files',
    (m) => {
      m.files.push({ id: 'other', path: 'other.json', format: 'json' });
      m.settings[0].target = { file: 'other', pointer: '/MOTD' };
    },
  ],
  ['a public query port', (m) => (m.runtime.query = { port: 5520, protocol: 'udp' })],
])('the cross-field checks allow %s', (_name, edit) => {
  expect(() => loadHytaleWith(edit)).not.toThrow();
});

test('a file that is not named after its package id fails', () => {
  expect(() => loadFiles({ 'copy.json': hytaleManifest })).toThrow('copy.json: /id must match the file name');
});

test('a reserved package id fails', () => {
  expect(() => loadFiles({ 'hytale.json': hytaleManifest }, ['www', 'hytale'])).toThrow(
    'hytale.json: /id "hytale" is reserved',
  );
});

test("the host's ssm-user uid fails as a data owner", () => {
  expect(() => loadHytaleWith((m) => (m.runtime.dataOwner.uid = 50000))).toThrow(
    "hytale.json: /runtime/dataOwner/uid 50000 is the host's ssm-user",
  );
});

test('a file that is not JSON fails with its name', () => {
  const dir = mkdtempSync(join(tmpdir(), 'catalog-'));
  tempDirs.push(dir);
  writeFileSync(join(dir, 'hytale.json'), '{');

  expect(() => loadCatalog(dir, [])).toThrow('hytale.json: is not valid JSON');
});

test('one error lists the problems in every file', () => {
  const load = () => loadFiles({ 'a.json': {}, 'hytale.json': hytaleWith((m) => (m.name = '')) });

  expect(load).toThrow('a.json: /id is required');
  expect(load).toThrow('hytale.json: /name ');
});

describe('disk estimates', () => {
  const loadBeside = (diskEstimateGiB: number) =>
    loadFiles({
      'hytale.json': hytaleManifest, // 6 GiB
      'other.json': hytaleWith((m) => Object.assign(m, { id: 'other', diskEstimateGiB })),
    });

  test('may add up to 80% of the data volume', () => {
    expect(loadBeside(10)).toHaveLength(2);
  });

  test('may not add up to more', () => {
    expect(() => loadBeside(11)).toThrow(
      'disk estimates add up to 17 GiB, but at most 16 GiB (80% of the data volume) is allowed',
    );
  });
});

describe('the worst-case server record', () => {
  const loadWithExtra = (maxLength: number) =>
    loadHytaleWith((m) =>
      m.settings.push({
        key: 'extra',
        label: 'Extra',
        group: 'General',
        target: { env: 'EXTRA' },
        schema: { type: 'string', maxLength, default: '' },
      }),
    );

  test('may be 4096 bytes', () => {
    expect(() => loadWithExtra(149)).not.toThrow();
  });

  test('may not be larger', () => {
    expect(() => loadWithExtra(150)).toThrow(
      'hytale.json: worst-case server record is 4102 bytes, but at most 4096 are allowed',
    );
  });
});

describe('the projection', () => {
  const project = (edit: Edit) => buildProjection(loadHytaleWith(edit)[0]);

  test('drops only the fields that the UI alone uses', () => {
    const projection = JSON.parse(project(() => {}));

    expect(Object.keys(projection).sort()).toEqual([
      'acknowledgements',
      'diskEstimateGiB',
      'files',
      'id',
      'runtime',
      'settings',
      'signals',
    ]);
    expect(projection.acknowledgements).toEqual([
      { id: 'hytale-server-policies', url: 'https://hytale.com/server-policies' },
    ]);
    expect(projection.runtime).toEqual(hytaleManifest.runtime);
    expect(projection.signals).toEqual(hytaleManifest.signals);
    expect(projection.files).toEqual(hytaleManifest.files);
    expect(projection.settings).toHaveLength(8);
    // `password` has a description and a widget, and `maxPlayers` has a unit.
    expect(setting(projection, 'password')).toEqual({
      key: 'password',
      target: { file: 'server', pointer: '/Password' },
      schema: { type: 'string', maxLength: 64, default: '' },
    });
    expect(setting(projection, 'maxPlayers')).toEqual({
      key: 'maxPlayers',
      target: { file: 'server', pointer: '/MaxPlayers' },
      schema: { type: 'integer', minimum: 1, maximum: 10, default: 10 },
    });
    expect(setting(projection, 'gameMode').schema.oneOf).toEqual([
      { const: 'Adventure', title: 'Adventure' },
      { const: 'Creative', title: 'Creative' },
    ]);
  });

  test('keeps the secret and required flags', () => {
    const projection = JSON.parse(
      project((m) => {
        Object.assign(m.settings[0], { secret: true, required: true, target: { env: 'NAME' } });
        delete m.settings[0].schema.default;
      }),
    );

    expect(projection.settings[0]).toMatchObject({ secret: true, required: true });
  });

  test('of a package without acknowledgements has none', () => {
    expect(JSON.parse(project((m) => delete m.acknowledgements))).not.toHaveProperty('acknowledgements');
  });

  test('of Hytale is 2231 bytes', () => {
    expect(Buffer.byteLength(project(() => {}))).toBe(2231);
  });

  test('may be 4096 bytes', () => {
    expect(() => loadHytaleWith((m) => (m.runtime.env.PAD = 'a'.repeat(1856)))).not.toThrow();
  });

  test('may not be larger', () => {
    expect(() => loadHytaleWith((m) => (m.runtime.env.PAD = 'a'.repeat(1857)))).toThrow(
      'hytale.json: projection is 4097 bytes, but at most 4096 are allowed',
    );
  });

  test('may not contain {{, which SSM rejects', () => {
    expect(() => loadHytaleWith((m) => (m.signals.readyPattern = '^a{{'))).toThrow(
      'hytale.json: projection contains {{',
    );
  });

  test('ignores {{ in a dropped field', () => {
    expect(() => loadHytaleWith((m) => (m.description = '{{'))).not.toThrow();
  });
});
