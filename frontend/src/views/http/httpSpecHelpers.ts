import { httpApi, type HTTPResponseWithTimings } from '../../modules/http/api';
import type { ImportedCollection, ResponseDiffResult, ResponseSnapshot } from '../../lib/types';

export interface DiffSideRow {
  leftNo?: number;
  leftText: string;
  leftOp: string;
  rightNo?: number;
  rightText: string;
  rightOp: string;
}

export function toResponseSnapshot(r: HTTPResponseWithTimings): ResponseSnapshot {
  return {
    status: r.status,
    statusText: r.statusText,
    durationMs: r.durationMs,
    headers: { ...(r.headers ?? {}) },
    body: r.body ?? '',
  };
}

export function buildSideDiffRows(hunks: ResponseDiffResult['bodyHunks']): DiffSideRow[] {
  const out: DiffSideRow[] = [];
  for (let i = 0; i < hunks.length; i++) {
    const cur = hunks[i];
    if (cur.op === 'equal') {
      out.push({
        leftNo: cur.leftNo,
        leftText: cur.text,
        leftOp: 'equal',
        rightNo: cur.rightNo,
        rightText: cur.text,
        rightOp: 'equal',
      });
    } else if (cur.op === 'remove' && hunks[i + 1]?.op === 'add') {
      const nxt = hunks[i + 1];
      out.push({
        leftNo: cur.leftNo,
        leftText: cur.text,
        leftOp: 'remove',
        rightNo: nxt.rightNo,
        rightText: nxt.text,
        rightOp: 'add',
      });
      i++;
    } else if (cur.op === 'remove') {
      out.push({ leftNo: cur.leftNo, leftText: cur.text, leftOp: 'remove', rightText: '', rightOp: 'empty' });
    } else {
      out.push({ leftText: '', leftOp: 'empty', rightNo: cur.rightNo, rightText: cur.text, rightOp: 'add' });
    }
  }
  return out;
}

function cleanRecord(src?: Record<string, string | undefined>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(src ?? {})) {
    if (typeof v === 'string') out[k] = v;
  }
  return out;
}

export async function saveImportedCollection(preview: ImportedCollection): Promise<{ name: string; count: number }> {
  const col = await httpApi.saveHTTPCollection({
    id: '',
    name: preview.name.trim() || 'Imported Collection',
    parentId: '',
  });
  let count = 0;
  for (const item of preview.requests) {
    const displayName = item.folder ? `${item.folder} / ${item.name}` : item.name;
    await httpApi.saveHTTPRequest({
      id: '',
      collectionId: col.id,
      name: displayName || `${item.request.method} ${item.request.url}`,
      request: {
        ...item.request,
        headers: cleanRecord(item.request.headers),
        multipart: item.request.multipart ? cleanRecord(item.request.multipart) : undefined,
      },
    });
    count++;
  }
  return { name: col.name, count };
}

export function downloadSpecFile(colName: string, json: string, suffix = '.openapi.json') {
  const slug = (colName || 'collection').toLowerCase().replace(/[^a-z0-9]+/g, '-');
  const blob = new Blob([json], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `${slug}${suffix}`;
  a.click();
  URL.revokeObjectURL(url);
}

export function downloadOpenAPIFile(colName: string, json: string) {
  downloadSpecFile(colName, json, '.openapi.json');
}

export function looksLikeInsomniaExport(rawJSON: string): boolean {
  try {
    const parsed = JSON.parse(rawJSON) as Record<string, unknown>;
    return parsed?._type === 'export' || parsed?.__export_format === 4;
  } catch {
    return false;
  }
}

export function looksLikeHARExport(raw: string): boolean {
  try {
    const parsed = JSON.parse(raw) as { log?: { entries?: unknown[]; version?: string } };
    return Boolean(parsed?.log && (Array.isArray(parsed.log.entries) || parsed.log.version?.startsWith('1.')));
  } catch {
    return false;
  }
}

export function looksLikeCurlCommand(raw: string): boolean {
  const t = raw.trim();
  return /^curl(\s|$)/i.test(t);
}
