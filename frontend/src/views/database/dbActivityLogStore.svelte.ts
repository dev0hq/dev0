export type ActivityLogStatus = 'ok' | 'err';

export interface ActivityLogEntryInput {
  connId: string;
  database: string;
  sql: string;
  durationMs: number;
  rowCount: number;
  status: ActivityLogStatus;
  error?: string;
  timestamp?: number;
}

export interface ActivityLogEntry {
  id: number;
  timestamp: number;
  connId: string;
  database: string;
  sql: string;
  durationMs: number;
  rowCount: number;
  status: ActivityLogStatus;
  error?: string;
}

export const MAX_ACTIVITY_LOG = 200;

/** Bounded ring buffer holding the most recent 200 executed SQL statements. */
export class DbActivityLogStore {
  private nextId = 1;
  entries = $state.raw<ActivityLogEntry[]>([]);
  count = $derived(this.entries.length);

  record = (input: ActivityLogEntryInput): ActivityLogEntry => {
    const entry: ActivityLogEntry = {
      id: this.nextId++,
      timestamp: input.timestamp ?? Date.now(),
      connId: input.connId,
      database: input.database,
      sql: input.sql,
      durationMs: input.durationMs,
      rowCount: input.rowCount,
      status: input.status,
      error: input.error,
    };
    const next = [entry, ...this.entries];
    this.entries = next.length > MAX_ACTIVITY_LOG ? next.slice(0, MAX_ACTIVITY_LOG) : next;
    return entry;
  };

  clear = () => {
    this.entries = [];
  };
}
