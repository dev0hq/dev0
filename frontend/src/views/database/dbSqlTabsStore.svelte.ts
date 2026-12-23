import { loadPref, savePref } from '../../lib/ui';
import { formatSQL, MAX_SQL_TABS, type SqlTab } from './sqlUtils';

const MAX_TAB_TITLE_LEN = 48;
const defaultTabs = (): SqlTab[] => [{ id: 'tab-1', title: 'Query 1', sql: '', dirty: false }];

function loadSavedTabs(connId: string): SqlTab[] {
  if (!connId) return defaultTabs();
  const raw = loadPref(`dbSqlTabs:${connId}`, '');
  if (!raw) return defaultTabs();
  try {
    const parsed = JSON.parse(raw) as SqlTab[];
    if (Array.isArray(parsed) && parsed.length > 0) {
      return parsed.slice(0, MAX_SQL_TABS).map((t, i) => ({
        id: typeof t.id === 'string' && t.id ? t.id : `tab-${i + 1}`,
        title: typeof t.title === 'string' && t.title ? t.title : `Query ${i + 1}`,
        sql: typeof t.sql === 'string' ? t.sql : '',
        dirty: Boolean(t.dirty),
      }));
    }
  } catch {
    // Ignore malformed saved tabs.
  }
  return defaultTabs();
}

export class DbSqlTabsStore {
  private readonly getConnId: () => string;
  private readonly focusEditor: () => void;
  private tabCounter = 2;

  sqlTabs = $state<SqlTab[]>(defaultTabs());
  activeSqlTabId = $state('tab-1');

  constructor(getConnId: () => string, focusEditor: () => void) {
    this.getConnId = getConnId;
    this.focusEditor = focusEditor;
  }

  get sql(): string {
    return this.sqlTabs.find((t) => t.id === this.activeSqlTabId)?.sql ?? this.sqlTabs[0]?.sql ?? '';
  }

  set sql(next: string) {
    const idx = this.sqlTabs.findIndex((t) => t.id === this.activeSqlTabId);
    if (idx < 0 || this.sqlTabs[idx].sql === next) return;
    this.sqlTabs[idx] = { ...this.sqlTabs[idx], sql: next, dirty: true };
    this.persist();
  }

  private persist() {
    const connId = this.getConnId();
    if (connId) savePref(`dbSqlTabs:${connId}`, JSON.stringify(this.sqlTabs));
  }

  restoreForConn(connId: string) {
    const restored = loadSavedTabs(connId);
    this.sqlTabs = restored;
    this.activeSqlTabId = restored[0].id;
  }

  addTab = (initialSql = '', title = '') => {
    if (this.sqlTabs.length >= MAX_SQL_TABS) return;
    const id = `tab-${Date.now()}-${this.tabCounter++}`;
    const label = title || `Query ${this.sqlTabs.length + 1}`;
    this.sqlTabs = [...this.sqlTabs, { id, title: label, sql: initialSql, dirty: false }];
    this.activeSqlTabId = id;
    this.persist();
    queueMicrotask(() => this.focusEditor());
  };

  renameTab = (id: string, title: string) => {
    const idx = this.sqlTabs.findIndex((t) => t.id === id);
    if (idx < 0) return;
    const trimmed = title.trim().slice(0, MAX_TAB_TITLE_LEN);
    if (!trimmed || trimmed === this.sqlTabs[idx].title) return;
    this.sqlTabs[idx] = { ...this.sqlTabs[idx], title: trimmed };
    this.persist();
  };

  markClean = (id = this.activeSqlTabId) => {
    const idx = this.sqlTabs.findIndex((t) => t.id === id);
    if (idx < 0 || !this.sqlTabs[idx].dirty) return;
    this.sqlTabs[idx] = { ...this.sqlTabs[idx], dirty: false };
    this.persist();
  };

  selectTab = (id: string) => {
    if (!this.sqlTabs.some((t) => t.id === id)) return;
    this.activeSqlTabId = id;
    queueMicrotask(() => this.focusEditor());
  };

  closeTab = (id: string) => {
    if (this.sqlTabs.length <= 1) return;
    const idx = this.sqlTabs.findIndex((t) => t.id === id);
    if (idx < 0) return;
    const nextTabs = this.sqlTabs.filter((t) => t.id !== id);
    this.sqlTabs = nextTabs;
    if (this.activeSqlTabId === id) {
      this.activeSqlTabId = nextTabs[Math.min(idx, nextTabs.length - 1)].id;
    }
    this.persist();
  };

  formatActive = () => {
    const formatted = formatSQL(this.sql);
    if (formatted !== this.sql) this.sql = formatted;
  };
}
