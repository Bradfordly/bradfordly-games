import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const META_SCHEMA_FILE = 'package.schema.json';

/** The manifest fields this code reads. `catalog/package.schema.json` is the full definition. */
export interface PackageManifest {
  id: string;
  settings: { key: string }[];
}

/** Reads every manifest in `dir`. Throws one error that lists every problem it finds. */
export function loadCatalog(dir: string, reservedIds: string[]): PackageManifest[] {
  const problems: string[] = [];
  const packages: PackageManifest[] = [];

  const files = readdirSync(dir).filter((file) => file.endsWith('.json') && file !== META_SCHEMA_FILE);
  for (const file of files.sort()) {
    const manifest = JSON.parse(readFileSync(join(dir, file), 'utf8'));
    if (reservedIds.includes(manifest.id)) problems.push(`${file}: /id "${manifest.id}" is reserved`);
    packages.push(manifest);
  }

  if (problems.length > 0) throw new Error(`Invalid game catalog:\n${problems.join('\n')}`);
  return packages;
}
