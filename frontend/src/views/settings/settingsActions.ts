import { coreApi, runtimeApi } from '../../lib/coreApi';
import type { ModuleSpec } from '../../lib/moduleTypes';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { databaseApi } from '../../modules/database/api';
import { settingsApi } from '../../modules/settings/api';
import type { Config, DetectedStack, EditorInfo } from '../../lib/types';
import { SETTINGS_TABS } from './settingsHelpers';

export function computeNextTabIndex(key: string, idx: number): number {
  if (key === 'ArrowRight' || key === 'ArrowDown') return (idx + 1) % SETTINGS_TABS.length;
  if (key === 'ArrowLeft' || key === 'ArrowUp') return (idx - 1 + SETTINGS_TABS.length) % SETTINGS_TABS.length;
  if (key === 'Home') return 0;
  if (key === 'End') return SETTINGS_TABS.length - 1;
  return -1;
}

export function mergeConfigFields(
  draftSnapshot: Config,
  baseSnapshot: Config,
  srcSnapshot: Config,
  fields: Array<keyof Config>,
): { draft: Config; baseline: Config } {
  const nextDraft: Record<string, unknown> = { ...draftSnapshot };
  const nextBase: Record<string, unknown> = { ...baseSnapshot };
  const src = srcSnapshot as unknown as Record<string, unknown>;
  for (const f of fields) {
    const val = src[f];
    nextDraft[f] = structuredClone(val);
    nextBase[f] = structuredClone(val);
  }
  return {
    draft: nextDraft as unknown as Config,
    baseline: nextBase as unknown as Config,
  };
}

export function computeToggledModules(
  modules: ModuleSpec[],
  draft: Config,
  id: string,
): { enabledModules: string[]; disabledModules: string[] } | { error: string } | null {
  const spec = modules.find((m) => m.id === id);
  if (spec?.required) return null;
  const isEnabled = (m: ModuleSpec) =>
    m.required ||
    (Array.isArray(draft.disabledModules)
      ? !draft.disabledModules.includes(m.id)
      : draft.enabledModules.includes(m.id));
  const set = new Set(modules.filter(isEnabled).map((m) => m.id));
  if (set.has(id)) {
    if (set.size <= 2) return { error: 'At least two modules must remain enabled.' };
    set.delete(id);
  } else {
    set.add(id);
  }
  return {
    enabledModules: Array.from(set),
    disabledModules: modules.filter((m) => !m.required && !set.has(m.id)).map((m) => m.id),
  };
}

export function buildCustomEditorEntry(
  name: string,
  path: string,
  argsText: string,
): NonNullable<Config['customEditors']>[number] {
  const id =
    name
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-|-$/g, '') || `editor-${Date.now()}`;
  const args = argsText.trim() ? argsText.trim().split(/\s+/) : ['{{.Path}}'];
  return { id, name: name.trim(), path: path.trim(), args };
}

export function sanitizeConfigForSave(snapshot: Config): Config {
  return {
    ...snapshot,
    tld: snapshot.tld.trim(),
    bindAddress: snapshot.bindAddress.trim(),
    accentOverride: (snapshot.accentOverride ?? '').trim(),
    wwwRoots: snapshot.wwwRoots.map((s) => s.trim()).filter(Boolean),
  };
}

export async function loadSecretsHealthCached(force = false): Promise<string> {
  return cachedFetch('settings:secretsHealth', 45_000, () => coreApi.getSecretsHealth(), force);
}

export async function loadEditorsCached(force = false): Promise<EditorInfo[]> {
  return cachedFetch('meta:editors', 60_000, () => runtimeApi.listEditors(), force);
}

export async function pruneBackupsAndInvalidate(): Promise<number> {
  const n = await databaseApi.pruneBackupsNow();
  invalidateCache('db:backups');
  return n;
}

export async function exportEncryptedBundle(pass: string): Promise<string> {
  return settingsApi.exportEncryptedProfile(pass);
}

export async function importEncryptedBundle(blob: string, pass: string): Promise<Config> {
  return settingsApi.importEncryptedProfile(blob, pass);
}

export async function exportPlainProfile(): Promise<string> {
  return settingsApi.exportProfile();
}

export async function saveProfileExportFile(content: string): Promise<string> {
  return coreApi.saveFileWithDialog('Save profile export', 'dev0-profile.json', 'JSON', '*.json', content);
}

export async function scanExternalStacksList(extraDir = ''): Promise<DetectedStack[]> {
  return runtimeApi.scanExternalStacks(extraDir);
}

export async function applyExternalStackImport(
  st: DetectedStack,
  importApache: boolean,
  importApachePort: number,
): Promise<Config> {
  return runtimeApi.applyStackImport(st, true, Boolean(st.services.apache) && importApache, importApachePort);
}

export async function saveStackProfileEntry(name: string, activePhp: string, defaultEditor: string): Promise<Config> {
  return settingsApi.saveStackProfile({ name: name.trim(), activePhp, defaultEditor });
}

export async function applyStackProfileEntry(name: string): Promise<Config> {
  return settingsApi.applyStackProfile(name);
}

export async function deleteStackProfileEntry(name: string): Promise<Config> {
  return settingsApi.deleteStackProfile(name);
}

export function invalidateAfterSave(): void {
  invalidateCache('settings:autostart');
  invalidateCache('meta:editors');
}
