import type { UiMenuItem } from '../ui';
import type { MailpitMessageDetail, MailpitMessageSummary } from '../../lib/types';

export const EMAIL_IFRAME_CSP = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src 'none';">`;
export const PAGE_SIZE = 50;

export function formatMailSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1)} KiB`;
}

export function formatMailTime(raw: string): string {
  if (!raw) return '';
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

export interface InboxMenuDeps {
  autoPoll: boolean;
  unreadCount: number;
  totalCount: number;
  onToggleAutoPoll: () => void;
  onMarkAllRead: () => void;
  onOpenWebUI: () => void;
  onClearAll: () => void;
}

export function buildInboxMenuItems(deps: InboxMenuDeps): UiMenuItem[] {
  return [
    {
      id: 'auto-poll',
      label: deps.autoPoll ? 'Stop auto-refresh' : 'Auto-refresh (4s)',
      icon: deps.autoPoll ? 'check' : 'clock',
      onSelect: deps.onToggleAutoPoll,
    },
    {
      id: 'mark-all',
      label: 'Mark all read',
      icon: 'check-circle',
      disabled: deps.unreadCount === 0,
      onSelect: deps.onMarkAllRead,
    },
    {
      id: 'open-ui',
      label: 'Open web UI',
      icon: 'external',
      onSelect: deps.onOpenWebUI,
    },
    { kind: 'separator', id: 'sep-clear' },
    {
      id: 'clear-all',
      label: 'Clear all messages',
      icon: 'trash',
      danger: true,
      disabled: deps.totalCount === 0,
      onSelect: deps.onClearAll,
    },
  ];
}

export interface MessageMenuDeps {
  selected: MailpitMessageDetail | null;
  selectedSummary: MailpitMessageSummary | null;
  selectedRaw: string;
  viewMode: 'text' | 'html' | 'headers' | 'raw';
  onToggleRead: (id: string, nextRead: boolean) => void;
  onCopyField: (text: string, label: string) => void;
  onToggleHtml: () => void;
  onToggleRaw: () => void;
  onDelete: (msg: MailpitMessageDetail) => void;
}

export function buildMessageMenuItems(deps: MessageMenuDeps): UiMenuItem[] {
  const { selected, selectedSummary, selectedRaw, viewMode } = deps;
  if (!selected) return [];
  const items: UiMenuItem[] = [];
  if (selectedSummary) {
    items.push({
      id: 'toggle-read',
      label: selectedSummary.read ? 'Mark unread' : 'Mark read',
      icon: selectedSummary.read ? 'mail' : 'check',
      onSelect: () => deps.onToggleRead(selected.id, !selectedSummary.read),
    });
  }
  items.push(
    {
      id: 'copy-sender',
      label: 'Copy sender',
      icon: 'copy',
      onSelect: () => deps.onCopyField(selected.from, 'sender'),
    },
    {
      id: 'copy-body',
      label: 'Copy body',
      icon: 'copy',
      onSelect: () =>
        deps.onCopyField(
          viewMode === 'html' ? selected.html : viewMode === 'raw' ? selectedRaw : selected.text || selected.html,
          viewMode,
        ),
    },
    { kind: 'separator', id: 'sep-view' },
  );
  if (selected.html) {
    items.push({
      id: 'toggle-html',
      label: viewMode === 'html' ? 'View text' : 'View HTML',
      icon: 'code',
      onSelect: deps.onToggleHtml,
    });
  }
  items.push(
    {
      id: 'toggle-raw',
      label: viewMode === 'raw' ? 'View parsed' : 'Raw .eml',
      icon: 'file-text',
      onSelect: deps.onToggleRaw,
    },
    { kind: 'separator', id: 'sep-del' },
    {
      id: 'delete',
      label: 'Delete message',
      icon: 'trash',
      danger: true,
      onSelect: () => deps.onDelete(selected),
    },
  );
  return items;
}
