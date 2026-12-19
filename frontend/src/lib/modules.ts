// Compatibility re-exports.
// Active module registration lives in src/lib/moduleLoader.ts + src/modules/<id>/index.ts.
export type { CommandEntry, ModuleManifest, ModuleSpec, ShellContext } from './moduleTypes';
export {
  collectCommands,
  collectModals,
  collectQuickActions,
  collectStatusItems,
  getKeepAliveIds,
  getVisibleModules,
  mergeModulesWithManifests,
  partitionRailModules,
  sortAndValidateModules,
} from './moduleRegistry';
