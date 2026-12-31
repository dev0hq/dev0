#!/usr/bin/env node
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const rawVersion = process.argv[2]?.trim().replace(/^v/, '');
if (!rawVersion || !/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(rawVersion)) {
  console.error('Usage: node scripts/bump-version.mjs <MAJOR.MINOR.PATCH[-prerelease]>');
  process.exit(1);
}

const coreMatch = rawVersion.match(/^(\d+)\.(\d+)\.(\d+)/);
if (!coreMatch) {
  console.error(`Invalid semver core in "${rawVersion}"`);
  process.exit(1);
}
const fileVersion = `${coreMatch[1]}.${coreMatch[2]}.${coreMatch[3]}.0`;

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');

function updateFile(relPath, replacer) {
  const fullPath = resolve(root, relPath);
  const before = readFileSync(fullPath, 'utf8');
  const after = replacer(before);
  if (after === before) {
    throw new Error(`No version literal updated in ${relPath}`);
  }
  writeFileSync(fullPath, after, 'utf8');
  console.log(`updated ${relPath} -> ${rawVersion}`);
}

updateFile('internal/app/app.go', (s) =>
  s.replace(/^(var AppVersion = ")[^"]+(")/m, `$1${rawVersion}$2`),
);

updateFile('frontend/src/lib/version.ts', (s) =>
  s.replace(/^(export const FALLBACK_APP_VERSION = ')[^']+(';)/m, `$1${rawVersion}$2`),
);

updateFile('frontend/package.json', (s) =>
  s.replace(/^(\s*"version":\s*")[^"]+(")/m, `$1${rawVersion}$2`),
);

updateFile('build/windows/info.json', (s) =>
  s
    .replace(/("file_version":\s*")[^"]+(")/, `$1${coreMatch[0]}$2`)
    .replace(/("ProductVersion":\s*")[^"]+(")/, `$1${rawVersion}$2`),
);

updateFile('build/windows/installer/dev0.nsi', (s) =>
  s
    .replace(/(!define APP_VERSION ")[^"]+(")/, `$1${rawVersion}$2`)
    .replace(/(!define APP_FILE_VERSION ")[^"]+(")/, `$1${fileVersion}$2`),
);

updateFile('build/windows/wails.exe.manifest', (s) =>
  s.replace(/(version=")\d+\.\d+\.\d+\.\d+(")/, `$1${fileVersion}$2`),
);

updateFile('cmd/dev0d/main.go', (s) =>
  s.replace(/^(var version = ")[^"]+(")/m, `$1${rawVersion}-dev$2`),
);

updateFile('internal/daemon/server.go', (s) =>
  s.replace(/^(\t\tcfg\.Version = ")[^"]+(")/m, `$1${rawVersion}-dev$2`),
);
