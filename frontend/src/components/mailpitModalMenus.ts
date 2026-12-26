import type { UiMenuItem } from './ui';
import { coreApi } from '../lib/coreApi';
import type { MailpitMessageDetail, MailpitMessageSummary } from '../lib/types';
import { servicesApi } from '../modules/services/api';
import { buildInboxMenuItems, buildMessageMenuItems } from './mailpit/mailpitHelpers';

export function makeMailpitInboxMenu(args: {
  autoPoll: boolean;
  unreadCount: number;
  totalCount: number;
  onToggleAutoPoll: () => void;
  onMarkAllRead: () => void;
  onClearAll: () => void;
  onLog: (source: string, level: string, message: string) => void;
}): UiMenuItem[] {
  return buildInboxMenuItems({
    autoPoll: args.autoPoll,
    unreadCount: args.unreadCount,
    totalCount: args.totalCount,
    onToggleAutoPoll: args.onToggleAutoPoll,
    onMarkAllRead: args.onMarkAllRead,
    onOpenWebUI: () => {
      void servicesApi
        .mailpitWebURL()
        .then((url) => {
          if (url) return coreApi.openURL(url);
        })
        .catch((err) => args.onLog('mailpit', 'err', String(err)));
    },
    onClearAll: args.onClearAll,
  });
}

export function makeMailpitMessageMenu(args: {
  selected: MailpitMessageDetail | null;
  selectedSummary: MailpitMessageSummary | null;
  selectedRaw: string;
  viewMode: 'text' | 'html' | 'headers' | 'raw';
  onToggleRead: (id: string, nextRead: boolean) => void;
  onCopyField: (text: string, label: string) => void;
  onToggleHtml: () => void;
  onToggleRaw: () => void;
  onDelete: (msg: MailpitMessageDetail) => void;
}): UiMenuItem[] {
  return buildMessageMenuItems(args);
}

export async function fetchMailpitLazyContent(
  id: string,
  target: 'headers' | 'raw',
): Promise<{ headers?: Record<string, string[]>; raw?: string }> {
  if (target === 'headers') {
    return { headers: await servicesApi.mailpitGetHeaders(id) };
  }
  return { raw: await servicesApi.mailpitGetRawMessage(id) };
}
