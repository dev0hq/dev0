import { tick } from 'svelte';
import { coreApi } from '../../lib/coreApi';
import { getVisibleModules } from '../../lib/moduleRegistry';
import type { ModuleSpec } from '../../lib/moduleTypes';
import {
  computeNextModuleToggleConfig,
  persistShellConfig,
  pruneVisitedKeepAlive,
  resolveAllowedView,
} from '../../lib/shellHelpers';
import type { Config, ThemeMode } from '../../lib/types';
import { applyShellAppearance, writeLastViewHint } from './shellHelpers';

export interface ShellActionDeps {
  getAllModules: () => ModuleSpec[];
  getVisibleModules: () => ModuleSpec[];
  getCfg: () => Config | null;
  setCfg: (next: Config) => void;
  getActiveView: () => string;
  setActiveView: (id: string) => void;
  getVisitedKeepAlive: () => Record<string, boolean>;
  setVisitedKeepAlive: (next: Record<string, boolean>) => void;
  setSaveState: (msg: string) => void;
  isUnmounted: () => boolean;
  ensureViewLoaded: (id: string) => Promise<void>;
  pushLog: (source: string, level: string, message: string) => void;
  emit: (event: string, data?: unknown) => void;
}

export function createShellActions(d: ShellActionDeps) {
  async function selectView(id: string) {
    const allowed = resolveAllowedView(d.getVisibleModules(), id);
    d.setActiveView(allowed);
    writeLastViewHint(allowed);
    await d.ensureViewLoaded(allowed);
    await tick();
    await coreApi.saveLastView(allowed);
  }

  function syncKeptAliveModules(nextCfg: Config) {
    const allModules = d.getAllModules();
    const enabled = new Set(
      getVisibleModules(allModules, nextCfg.enabledModules, nextCfg.disabledModules).map((m) => m.id),
    );
    d.setVisitedKeepAlive(pruneVisitedKeepAlive(d.getVisitedKeepAlive(), enabled));
    if (!enabled.has(d.getActiveView())) {
      void selectView(allModules.find((m) => enabled.has(m.id))?.id ?? 'settings');
    }
  }

  function handleSaveConfig(next: Config, note = 'Settings saved'): Promise<Config | null> {
    const prev = d.getCfg();
    return persistShellConfig({
      next,
      saveConfig: coreApi.saveConfig,
      isUnmounted: d.isUnmounted,
      onSaving: () => d.setSaveState('Saving'),
      onSaved: (saved) => {
        d.setCfg(saved);
        applyShellAppearance(saved);
        syncKeptAliveModules(saved);
        d.setSaveState(note);
        d.pushLog('config', 'ok', note);
        d.emit('config:saved', { prev, next: saved });
      },
      onError: (msg) => {
        d.setSaveState(msg);
        d.pushLog('config', 'err', msg);
      },
    });
  }

  async function setTheme(mode: ThemeMode) {
    const cur = d.getCfg();
    if (!cur) return;
    const next = { ...cur, theme: mode };
    d.setCfg(next);
    applyShellAppearance(next);
    await handleSaveConfig(next, `Theme set to ${mode}`);
  }

  async function handleConfigImported(next: Config) {
    d.setCfg(next);
    applyShellAppearance(next);
    syncKeptAliveModules(next);
    d.emit('services:refresh');
    d.emit('sites:refresh');
  }

  function toggleModule(id: string) {
    const cur = d.getCfg();
    if (!cur) return;
    const nextCfg = computeNextModuleToggleConfig(d.getAllModules(), d.getVisibleModules(), cur, id);
    if (!nextCfg) return;
    d.setCfg(nextCfg);
    syncKeptAliveModules(nextCfg);
  }

  return { selectView, setTheme, handleSaveConfig, handleConfigImported, toggleModule };
}
