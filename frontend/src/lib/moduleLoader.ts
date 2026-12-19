import type { ModuleSpec } from './moduleTypes';
import { sortAndValidateModules } from './moduleRegistry';

interface ModuleExport {
  default: ModuleSpec;
}

// Auto-discover every self-contained module under frontend/src/modules/<id>/index.ts.
// Adding a new frontend module requires zero edits to App.svelte, modules.ts, or SettingsView.svelte.
const discovered = import.meta.glob<ModuleExport>('../modules/*/index.ts', { eager: true });

export const DISCOVERED_MODULES: ModuleSpec[] = sortAndValidateModules(
  Object.values(discovered).map((mod) => mod.default),
);
