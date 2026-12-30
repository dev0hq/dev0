#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, '..');

const errors = [];

function readText(rel) {
  return fs.readFileSync(path.join(root, rel), 'utf8');
}

function exists(rel) {
  return fs.existsSync(path.join(root, rel));
}

function walkFiles(dir, predicate, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (['.git', 'node_modules', 'dist', 'cache', 'build', 'bindings'].includes(entry.name)) {
        continue;
      }
      walkFiles(full, predicate, out);
    } else if (predicate(full)) {
      out.push(full);
    }
  }
  return out;
}

// 1. Verify required JSON schemas exist and parse cleanly.
const requiredSchemas = [
  'docs/public/schemas/config.v11.schema.json',
  'docs/public/schemas/dev0.v11.schema.json',
  'docs/public/schemas/plugin.v10.schema.json',
  'docs/public/schemas/service.v2.schema.json',
  'docs/public/schemas/service.v3.schema.json',
];
for (const rel of requiredSchemas) {
  if (!exists(rel)) {
    errors.push(`Missing required schema: ${rel}`);
    continue;
  }
  try {
    const schema = JSON.parse(readText(rel));
    if (!schema.$schema || !schema.type || !schema.properties) {
      errors.push(`Schema ${rel} is missing $schema, type, or properties`);
    }
  } catch (err) {
    errors.push(`Invalid JSON in schema ${rel}: ${err.message}`);
  }
}

// 2. Verify VitePress sidebar links resolve to real markdown pages.
const configMts = readText('docs/.vitepress/config.mts');
const sidebarSection = configMts.slice(configMts.indexOf('sidebar:'));
const linkMatches = [...sidebarSection.matchAll(/link:\s*'(\/[^']+)'/g)];
if (linkMatches.length === 0) {
  errors.push('No sidebar links found in docs/.vitepress/config.mts');
}
for (const m of linkMatches) {
  const link = m[1];
  const rel = path.join('docs', `${link.slice(1)}.md`);
  const relIndex = path.join('docs', link.slice(1), 'index.md');
  if (!exists(rel) && !exists(relIndex)) {
    errors.push(`Dead VitePress sidebar link: ${link} (expected ${rel})`);
  }
}

// 3. Verify every /schemas/*.json reference in docs/ resolves under docs/public/schemas/.
const docFiles = walkFiles(path.join(root, 'docs'), (f) => /\.(md|vue|mts)$/.test(f));
for (const file of docFiles) {
  const text = fs.readFileSync(file, 'utf8');
  const relFile = path.relative(root, file).replace(/\\/g, '/');
  for (const m of text.matchAll(/\/schemas\/([A-Za-z0-9._-]+\.json)/g)) {
    const schemaRel = `docs/public/schemas/${m[1]}`;
    if (!exists(schemaRel)) {
      errors.push(`${relFile}: broken schema reference /schemas/${m[1]}`);
    }
  }
}

// 4. Verify Go fuzz target count matches .github/workflows/fuzz.yml.
const goTestFiles = walkFiles(root, (f) => f.endsWith('_test.go') && !f.includes(`${path.sep}frontend${path.sep}`));
const fuzzTargets = new Set();
for (const file of goTestFiles) {
  const text = fs.readFileSync(file, 'utf8');
  const relDir = path.relative(root, path.dirname(file)).replace(/\\/g, '/');
  const pkg = relDir ? `./${relDir}` : '.';
  for (const m of text.matchAll(/^func\s+(Fuzz[A-Za-z0-9_]+)\s*\(\s*[A-Za-z0-9_]+\s*\*testing\.F\s*\)/gm)) {
    fuzzTargets.add(`${pkg}:${m[1]}`);
  }
}
const fuzzYml = readText('.github/workflows/fuzz.yml');
const ymlFuzzTargets = new Set([...fuzzYml.matchAll(/"(\.\/[^"]*:Fuzz[A-Za-z0-9_]+)"/g)].map((m) => m[1]));
if (fuzzTargets.size !== ymlFuzzTargets.size) {
  errors.push(`Fuzz target count drift: ${fuzzTargets.size} in Go tests vs ${ymlFuzzTargets.size} in fuzz.yml`);
}

// 5. Verify frontend unit test count matches frontend/package.json test script.
const feTestFiles = walkFiles(path.join(root, 'frontend', 'src'), (f) => f.endsWith('.test.ts'));
const fePkg = JSON.parse(readText('frontend/package.json'));
const listedFeTests = (fePkg.scripts?.test ?? '').match(/src\/[^\s'"]+\.test\.ts/g) ?? [];
if (feTestFiles.length !== listedFeTests.length) {
  errors.push(`Frontend test count drift: ${feTestFiles.length} on disk vs ${listedFeTests.length} in frontend/package.json`);
}

// 6. Verify AppVersion matches FALLBACK_APP_VERSION.
const appGo = readText('internal/app/app.go');
const verTs = readText('frontend/src/lib/version.ts');
const goVerMatch = appGo.match(/AppVersion\s*=\s*"([^"]+)"/);
const tsVerMatch = verTs.match(/FALLBACK_APP_VERSION\s*=\s*['"]([^'"]+)['"]/);
if (!goVerMatch || !tsVerMatch || goVerMatch[1] !== tsVerMatch[1]) {
  errors.push(`Version drift: app.go=${goVerMatch?.[1] ?? 'missing'} vs version.ts=${tsVerMatch?.[1] ?? 'missing'}`);
}

// 7. Verify all migration docs are linked from the VitePress sidebar.
const migrationFiles = fs
  .readdirSync(path.join(root, 'docs', 'migration'))
  .filter((f) => f.endsWith('.md'))
  .sort();
for (const file of migrationFiles) {
  const expectedLink = `/migration/${file.replace(/\.md$/, '')}`;
  if (!sidebarSection.includes(`'${expectedLink}'`)) {
    errors.push(`Migration doc docs/migration/${file} is not linked in docs/.vitepress/config.mts`);
  }
}

// 8. Verify e2e/README.md spec count matches e2e/*.spec.mjs on disk.
const e2eSpecs = fs.readdirSync(path.join(root, 'e2e')).filter((f) => f.endsWith('.spec.mjs'));
const e2eReadme = readText('e2e/README.md');
const readmeSpecMatch = e2eReadme.match(/## Spec Files \((\d+) files/);
if (readmeSpecMatch && Number(readmeSpecMatch[1]) !== e2eSpecs.length) {
  errors.push(`e2e/README.md reports ${readmeSpecMatch[1]} spec files, found ${e2eSpecs.length} on disk`);
}

if (errors.length > 0) {
  console.error('docs-sync check failed:');
  for (const err of errors) {
    console.error(`  - ${err}`);
  }
  process.exit(1);
}

console.log(
  `docs-sync OK: schemas=${requiredSchemas.length}, sidebarLinks=${linkMatches.length}, fuzz=${fuzzTargets.size}, feTests=${feTestFiles.length}, e2eSpecs=${e2eSpecs.length}, version=${goVerMatch[1]}`
);
