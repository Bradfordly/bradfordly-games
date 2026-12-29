import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { Ajv2020, type ErrorObject, type ValidateFunction } from 'ajv/dist/2020';
import metaSchema from '../../catalog/package.schema.json';

const META_SCHEMA_FILE = 'package.schema.json';

/** The manifest fields this code reads. `catalog/package.schema.json` is the full definition. */
export interface PackageManifest {
  id: string;
  runtime: {
    ports: { port: number; protocol: string; exposure: string }[];
    query?: { port: number; protocol: string };
    env: Record<string, string>;
  };
  files: { id: string; path: string }[];
  settings: Setting[];
}

interface Setting {
  key: string;
  target: { env: string } | { file: string; pointer: string };
  /** A JSON Schema fragment for the setting's value. */
  schema: { oneOf?: { const: unknown }[]; default?: unknown };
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
function crossFieldProblems({ runtime, files, settings }: PackageManifest): string[] {
  const problems = [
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

/** Reads every manifest in `dir`. Throws one error that lists every problem it finds. */
export function loadCatalog(dir: string, reservedIds: string[]): PackageManifest[] {
  const problems: string[] = [];
  const packages: PackageManifest[] = [];

  const files = readdirSync(dir).filter((file) => file.endsWith('.json') && file !== META_SCHEMA_FILE);
  for (const file of files.sort()) {
    const manifest: unknown = JSON.parse(readFileSync(join(dir, file), 'utf8'));
    if (!matchesMetaSchema(manifest)) {
      problems.push(...schemaProblems(matchesMetaSchema.errors ?? []).map((problem) => `${file}: ${problem}`));
      continue;
    }
    problems.push(...crossFieldProblems(manifest).map((problem) => `${file}: ${problem}`));
    if (reservedIds.includes(manifest.id)) problems.push(`${file}: /id "${manifest.id}" is reserved`);
    packages.push(manifest);
  }

  if (problems.length > 0) throw new Error(`Invalid game catalog:\n${problems.join('\n')}`);
  return packages;
}
