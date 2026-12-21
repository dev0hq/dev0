import type { Component } from 'svelte';
import type { Config, Paths, ThemeMode } from './types';

/** Backend module manifest returned inside BootstrapPayload.modules. */
export interface ModuleManifest {
  id: string;
  label: string;
  description: string;
  icon: string;
  order: number;
  defaultEnabled: boolean;
  pinnedBottom?: boolean;
  keepAlive?: boolean;
  required?: boolean;
}

export interface CommandEntry {
  id: string;
  label: string;
  group: string;
  shortcut?: string;
  keywords?: string[];
  action: () => void | Promise<void>;
}

export interface StatusItemSpec {
  id: string;
  order?: number;
  label: (ctx: ShellContext) => string;
  tooltip?: (ctx: ShellContext) => string;
  tone?: (ctx: ShellContext) => 'ok' | 'warn' | 'err' | 'muted';
  onClick?: (ctx: ShellContext) => void;
  visible?: (ctx: ShellContext) => boolean;
}

export interface RailBadge {
  text?: string;
  tone: 'ok' | 'warn' | 'err';
  title?: string;
}

export interface ModalSpec {
  id: string;
  load: () => Promise<{ default: Component<{ ctx: ShellContext; onClose: () => void }> }>;
}

export interface QuickActionSpec {
  id: string;
  label: string;
  icon?: string;
  order?: number;
  onClick: (ctx: ShellContext) => void;
}

export type ModuleGroup = 'stack' | 'data' | 'remote' | 'inspect';

export type ShellEventHandler = (payload?: unknown) => void;

/** Core shell context passed to every module view, command, status item, and modal. */
export interface ShellContext {
  readonly version: string;
  readonly platform: string;
  readonly goVersion: string;
  readonly paths: Paths;
  readonly cfg: Config;
  readonly saveState: string;
  readonly activeView: string;
  readonly windowName?: string;
  readonly windowTargetId?: string;
  readonly modules: ModuleSpec[];
  readonly moduleData: Record<string, unknown>;
  getData<T>(key: string, fallback: T): T;
  setData<T>(key: string, value: T): void;
  selectView(id: string): Promise<void>;
  setTheme(mode: ThemeMode): Promise<void>;
  applyAppearance(cfg: Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'>): void;
  saveConfig(next: Config, note?: string): Promise<Config | null>;
  onConfigImported(next: Config): Promise<void>;
  toggleModule(id: string): void;
  pushLog(source: string, level: string, message: string): void;
  clearLogs(): Promise<void>;
  toggleLogs(): void;
  openModal(id: string): void;
  closeModal(id: string): void;
  openPalette(): void;
  runDeduped(key: string, task: () => Promise<void>): Promise<void>;
  emit(event: string, payload?: unknown): void;
  on(event: string, handler: ShellEventHandler): () => void;
}

/**
 * Self-contained frontend module definition.
 * Adding a new folder under frontend/src/modules/<id>/index.ts auto-registers it with the shell.
 */
export interface ModuleSpec {
  id: string;
  label: string;
  description: string;
  /** Built-in Icon name, or supply iconComponent so new modules never touch Icon.svelte. */
  icon: string;
  /** Optional custom Svelte icon component ({ size?: number }) avoiding Icon.svelte edits. */
  iconComponent?: Component<{ size?: number }>;
  order: number;
  /** Optional left-rail domain cluster. */
  group?: ModuleGroup;
  /** Optional intra-cluster display order (overrides backend manifest order inside the cluster). */
  groupOrder?: number;
  defaultEnabled?: boolean;
  pinnedBottom?: boolean;
  keepAlive?: boolean;
  required?: boolean;
  /** Lazy dynamic importer for the module root view. */
  load: () => Promise<{ default: Component<{ ctx: ShellContext }> }>;
  /** Optional Ctrl+K commands contributed by this module while enabled. */
  commands?: (ctx: ShellContext) => CommandEntry[];
  /** Optional status bar items contributed by this module while enabled. */
  statusItems?: StatusItemSpec[];
  /** Optional title bar quick actions contributed by this module while enabled. */
  quickActions?: QuickActionSpec[];
  /** Optional shell modals owned by this module, opened via ctx.openModal(modal.id). */
  modals?: ModalSpec[];
  /** Optional live status dot/count rendered on the rail button. */
  badge?: (ctx: ShellContext) => RailBadge | null;
  /** Optional hook called once on boot (after bootstrap resolves) if this module is enabled. */
  onBoot?: (ctx: ShellContext) => void | Promise<void>;
}
