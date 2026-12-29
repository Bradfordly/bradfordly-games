import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { Ajv2020, type ErrorObject } from 'ajv/dist/2020';
import metaSchema from '../../catalog/package.schema.json';

const META_SCHEMA_FILE = 'package.schema.json';

/** The manifest fields this code reads. `catalog/package.schema.json` is the full definition. */
export interface PackageManifest {
  id: string;
  settings: { key: string }[];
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
    if (reservedIds.includes(manifest.id)) problems.push(`${file}: /id "${manifest.id}" is reserved`);
    packages.push(manifest);
  }

  if (problems.length > 0) throw new Error(`Invalid game catalog:\n${problems.join('\n')}`);
  return packages;
}
