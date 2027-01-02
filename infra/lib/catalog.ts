import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { Ajv2020, type ErrorObject, type ValidateFunction } from 'ajv/dist/2020';
import metaSchema from '../../catalog/package.schema.json';
import { DATA_VOLUME_GIB, SSM_USER_UID } from './host';

const META_SCHEMA_FILE = 'package.schema.json';
const MAX_DISK_GIB = DATA_VOLUME_GIB * 0.8;
/** What a standard SSM parameter holds. */
const MAX_PARAMETER_BYTES = 4096;

/** The manifest fields this code reads. `catalog/package.schema.json` is the full definition. */
export interface PackageManifest {
  id: string;
  name: string;
  description: string;
  attribution: string[];
  acknowledgements?: { id: string; text: string }[];
  diskEstimateGiB: number;
  runtime: {
    dataOwner: { uid: number };
    ports: { port: number; protocol: string; exposure: string }[];
    query?: { port: number; protocol: string };
    egressPorts?: { port: number; protocol: string }[];
    env: Record<string, string>;
  };
  files: { id: string; path: string }[];
  settings: Setting[];
}

interface Setting {
  key: string;
  label: string;
  description?: string;
  group: string;
  widget?: string;
  unit?: string;
  secret?: true;
  target: { env: string } | { file: string; pointer: string };
  /** A JSON Schema fragment for the setting's value. */
  schema: { type: string; oneOf?: { const: unknown }[]; maxLength?: number; default?: unknown };
}

// `verbose` adds the failing rule to each error, for `describe`.
const ajv = new Ajv2020({ allErrors: true, strictTypes: true, verbose: true });
const matchesMetaSchema = ajv.compile<PackageManifest>(metaSchema);

/** Turns a schema error into `<path> <problem>`, where the path names the failing field. */
function describe({ instancePath, propertyName, keyword, params, schema, message }: ErrorObject): string {
  switch (keyword) {
    case 'required':
    case 'dependentRequired':
      return `${instancePath}/${params.missingProperty} is required`;
    case 'additionalProperties':
      return `${instancePath}/${params.additionalProperty} is not a known field`;
    case 'false schema':
      return `${instancePath} is not allowed here`;
    case 'not':
      return `${instancePath} must not match ${JSON.stringify(schema)}`;
    default:
      return `${instancePath}${propertyName === undefined ? '' : `/${propertyName}`} ${message}`;
  }
}

// These only say that a nested rule failed, and the nested rule has its own error.
const WRAPPER_KEYWORDS = ['if', 'propertyNames'];

function schemaProblems(errors: ErrorObject[]): string[] {
  return errors.filter(({ keyword }) => !WRAPPER_KEYWORDS.includes(keyword)).map(describe);
}

/** The rules that compare fields with each other, which the meta-schema can't express. */
function crossFieldProblems({ acknowledgements = [], runtime, files, settings }: PackageManifest): string[] {
  const problems = [
    ...repeated(acknowledgements.map(({ id }) => id)).map((id) => `acknowledgement id ${id} is used more than once`),
    ...repeated(settings.map(({ key }) => key)).map((key) => `setting key ${key} is used more than once`),
    ...repeated(files.map(({ id }) => id)).map((id) => `file id ${id} is used more than once`),
    ...repeated(files.map(({ path }) => path)).map((path) => `file path ${path} is used more than once`),
    ...settings.flatMap(valueProblems),
  ];

  const envNames = settings.flatMap(({ target }) => ('env' in target ? [target.env] : []));
  for (const name of repeated([...Object.keys(runtime.env), ...envNames])) {
    problems.push(`env name ${name} is used more than once`);
  }

  const pointers = new Map<string, string[]>(files.map(({ id }) => [id, []]));
  for (const { key, target } of settings) {
    if ('env' in target) continue;
    const inFile = pointers.get(target.file);
    if (inFile) inFile.push(target.pointer);
    else problems.push(`setting ${key}: file ${target.file} is not in /files`);
  }
  for (const [file, inFile] of pointers) {
    problems.push(...pointerProblems(inFile).map((problem) => `file ${file}: ${problem}`));
  }

  const { ports, query } = runtime;
  const isQueryPort = ({ port, protocol, exposure }: (typeof ports)[number]) =>
    exposure === 'public' && port === query?.port && protocol === query.protocol;
  if (query && !ports.some(isQueryPort)) problems.push('/runtime/query must be one of the public ports');

  return problems;
}

/** Checks a setting's default and choices against its own schema fragment. */
function valueProblems({ key, schema }: Setting): string[] {
  let validate: ValidateFunction;
  try {
    validate = ajv.compile(schema);
  } catch (error) {
    return [`setting ${key}: schema does not compile: ${(error as Error).message}`];
  }

  const consts = (schema.oneOf ?? []).map((choice) => choice.const);
  const values = consts.map((value) => ({ name: `const ${JSON.stringify(value)}`, value }));
  if (schema.default !== undefined) values.push({ name: 'default', value: schema.default });

  return [
    ...repeated(consts.map((value) => JSON.stringify(value))).map((value) => `oneOf has ${value} more than once`),
    ...values.flatMap(({ name, value }) =>
      validate(value) ? [] : (validate.errors ?? []).map(({ message }) => `${name} ${message}`),
    ),
  ].map((problem) => `setting ${key}: ${problem}`);
}

function pointerProblems(pointers: string[]): string[] {
  return [
    ...repeated(pointers).map((pointer) => `pointer ${pointer} is used more than once`),
    ...pointers.flatMap((outer) =>
      pointers
        .filter((inner) => inner.startsWith(`${outer}/`))
        .map((inner) => `pointer ${outer} contains ${inner}`),
    ),
  ];
}

function repeated(values: string[]): string[] {
  return [...new Set(values.filter((value, i) => values.indexOf(value) !== i))];
}

/** The rules that depend on the host, the reserved names or SSM's size limit. */
function limitProblems(manifest: PackageManifest, file: string, reservedIds: string[]): string[] {
  const { id, runtime } = manifest;
  const problems: string[] = [];
  if (file !== `${id}.json`) problems.push('/id must match the file name');
  if (reservedIds.includes(id)) problems.push(`/id "${id}" is reserved`);
  if (runtime.dataOwner.uid === SSM_USER_UID) {
    problems.push(`/runtime/dataOwner/uid ${SSM_USER_UID} is the host's ssm-user`);
  }

  const projection = buildProjection(manifest);
  if (projection.includes('{{')) problems.push('projection contains {{, which SSM rejects');
  for (const [name, value] of [
    ['projection', projection],
    ['worst-case server record', worstCaseRecord(manifest)],
  ]) {
    const bytes = Buffer.byteLength(value);
    if (bytes > MAX_PARAMETER_BYTES) {
      problems.push(`${name} is ${bytes} bytes, but at most ${MAX_PARAMETER_BYTES} are allowed`);
    }
  }
  return problems;
}

/** SSM parameter path for a package projection (ADR-0004). */
export function packageParameterName(id: string): string {
  return `/bradfordly-games/packages/${id}`;
}

/** The manifest as compact JSON for SSM, without the fields that only the UI uses (ADR-0004). */
export function buildProjection(manifest: PackageManifest): string {
  const { name, description, attribution, acknowledgements, settings, ...rest } = manifest;
  return JSON.stringify({
    ...rest,
    acknowledgements: acknowledgements?.map(({ text, ...kept }) => kept),
    settings: settings.map(({ label, description, group, widget, unit, ...kept }) => kept),
  });
}

/** The longest server record (ADR-0004, "Server records and secrets") that a package's settings allow. */
function worstCaseRecord({ acknowledgements = [], settings }: PackageManifest): string {
  const timestamp = '2026-10-13T18:00:00Z';
  return JSON.stringify({
    v: 1,
    createdAt: timestamp,
    createdBy: escapedText(128), // Cognito's username limit
    acknowledged: Object.fromEntries(acknowledgements.map(({ id }) => [id, timestamp])),
    values: Object.fromEntries(settings.filter(({ secret }) => !secret).map((s) => [s.key, longestValue(s)])),
    lifecycle: { idleEmptyMinutes: 60, idleNoJoinMinutes: 60, peerMinPackets: 1000 },
    secretsSet: settings.filter(({ secret }) => secret).map(({ key }) => key),
  });
}

function longestValue({ schema }: Setting): string | boolean {
  switch (schema.type) {
    case 'boolean':
      return false;
    case 'string': {
      const choices = schema.oneOf?.map((choice) => [...String(choice.const)].length);
      return escapedText(choices ? Math.max(...choices) : schema.maxLength!);
    }
    default:
      return 'x'.repeat(22); // 24 bytes with its quotes, like -1.2345678901234567e-308
  }
}

/** Stands in for `length` characters that JSON escapes to 6 bytes each, such as \u003c. */
function escapedText(length: number): string {
  return 'x'.repeat(6 * length);
}

function loadManifest(
  dir: string,
  file: string,
  reservedIds: string[],
): { manifest?: PackageManifest; problems: string[] } {
  let manifest: unknown;
  try {
    manifest = JSON.parse(readFileSync(join(dir, file), 'utf8'));
  } catch (error) {
    return { problems: [`is not valid JSON: ${(error as Error).message}`] };
  }
  // The other checks rely on the shape that the meta-schema guarantees.
  if (!matchesMetaSchema(manifest)) return { problems: schemaProblems(matchesMetaSchema.errors ?? []) };
  return {
    manifest,
    problems: [...crossFieldProblems(manifest), ...limitProblems(manifest, file, reservedIds)],
  };
}

/** Reads every manifest in `dir`. Throws one error that lists every problem it finds. */
export function loadCatalog(dir: string, reservedIds: string[]): PackageManifest[] {
  const problems: string[] = [];
  const packages: PackageManifest[] = [];

  const files = readdirSync(dir).filter((file) => file.endsWith('.json') && file !== META_SCHEMA_FILE);
  for (const file of files.sort()) {
    const { manifest, problems: found } = loadManifest(dir, file, reservedIds);
    problems.push(...found.map((problem) => `${file}: ${problem}`));
    if (manifest) packages.push(manifest);
  }

  const diskGiB = packages.reduce((sum, { diskEstimateGiB }) => sum + diskEstimateGiB, 0);
  if (diskGiB > MAX_DISK_GIB) {
    problems.push(
      `disk estimates add up to ${diskGiB} GiB, but at most ${MAX_DISK_GIB} GiB (80% of the data volume) is allowed`,
    );
  }

  if (problems.length > 0) throw new Error(`Invalid game catalog:\n${problems.join('\n')}`);
  return packages;
}
