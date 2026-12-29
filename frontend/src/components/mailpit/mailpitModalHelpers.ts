import type { Component } from 'svelte';
import { servicesApi, type MailpitHTMLAuditReport, type SMTPFallbackStatus } from '../../modules/services/api';
import type { MailpitMessageDetail, MailpitMessageSummary } from '../../lib/types';

export const EMPTY_SMTP_FALLBACK: SMTPFallbackStatus = {
  running: false,
  addr: '',
  port: 0,
  messageCount: 0,
  unreadCount: 0,
};

export type MailpitAuditDialogComponent = Component<{
  open: boolean;
  subject: string;
  report: MailpitHTMLAuditReport | null;
  loading: boolean;
  errorMsg: string;
  onClose: () => void;
}>;

export async function loadMailpitAuditDialog(): Promise<MailpitAuditDialogComponent> {
  const mod = await import('./MailpitAuditDialog.svelte');
  return mod.default;
}

export async function fetchMailpitInboxMeta(): Promise<{
  tags: string[];
  isLoopback: boolean;
  fallbackStatus: SMTPFallbackStatus;
}> {
  const [tags, isLoopback, fallbackStatus] = await Promise.all([
    servicesApi.mailpitListTags().catch(() => [] as string[]),
    servicesApi.mailpitIsLoopback().catch(() => true),
    servicesApi.getSMTPFallbackStatus().catch(() => EMPTY_SMTP_FALLBACK),
  ]);
  return { tags, isLoopback, fallbackStatus };
}

export async function toggleSMTPFallbackEngine(running: boolean, port = 1025): Promise<SMTPFallbackStatus> {
  if (running) {
    await servicesApi.stopSMTPFallback();
    return EMPTY_SMTP_FALLBACK;
  }
  return servicesApi.startSMTPFallback(port);
}

export async function fetchMailpitPage(search: string, selectedTag: string, start: number, pageSize: number) {
  return selectedTag
    ? servicesApi.mailpitSearchMessagesByTag(search.trim(), selectedTag, start, pageSize)
    : servicesApi.mailpitSearchMessages(search.trim(), start, pageSize);
}

export function hasExternalImagesInHTML(html: string | undefined): boolean {
  return Boolean(html && /<img[^>]+src=["']https?:/i.test(html));
}

export function buildMailpitSearchQuery(search: string, selectedTag: string): string {
  const q = search.trim();
  if (!selectedTag) return q;
  const tagExpr = `tag:"${selectedTag.replaceAll('"', '\\"')}"`;
  return q ? `${tagExpr} ${q}` : tagExpr;
}

export function nextMailpitMessageId(
  messages: MailpitMessageSummary[],
  selectedId: string | undefined,
  key: string,
): string | null {
  if (messages.length === 0) return null;
  if (key !== 'j' && key !== 'ArrowDown' && key !== 'k' && key !== 'ArrowUp') return null;
  const idx = messages.findIndex((m) => m.id === selectedId);
  const delta = key === 'j' || key === 'ArrowDown' ? 1 : -1;
  const nextIdx = idx < 0 ? 0 : (idx + delta + messages.length) % messages.length;
  return messages[nextIdx]?.id ?? null;
}

export function computeUnreadAfterToggle(
  messages: MailpitMessageSummary[],
  unreadCount: number,
  id: string,
  nextRead: boolean,
): { messages: MailpitMessageSummary[]; unreadCount: number } {
  const prev = messages.find((m) => m.id === id)?.read;
  const nextMessages = messages.map((m) => (m.id === id ? { ...m, read: nextRead } : m));
  const nextUnread =
    prev !== undefined && prev !== nextRead ? Math.max(0, unreadCount + (nextRead ? -1 : 1)) : unreadCount;
  return { messages: nextMessages, unreadCount: nextUnread };
}

export function findSelectedSummary(
  messages: MailpitMessageSummary[],
  selected: MailpitMessageDetail | null,
): MailpitMessageSummary | null {
  return selected ? (messages.find((m) => m.id === selected.id) ?? null) : null;
}
