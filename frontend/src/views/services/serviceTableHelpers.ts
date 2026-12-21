import type { UiMenuItem } from '../../components/ui';
import type { PortOwner, ServiceStatus } from '../../lib/types';

export function isValidHTTPSURL(raw: string): boolean {
  try {
    const parsed = new URL(raw.trim());
    return parsed.protocol === 'https:' && parsed.hostname.length > 0;
  } catch {
    return false;
  }
}

export function sparklinePoints(history: number[] | undefined): string {
  if (!history || history.length < 2) return '';
  const w = 52;
  const h = 14;
  const maxV = Math.max(...history, 1);
  const minV = Math.min(...history, 0);
  const span = Math.max(maxV - minV, 1);
  return history
    .map((val, idx) => {
      const x = (idx / (history.length - 1)) * w;
      const y = h - 1 - ((val - minV) / span) * (h - 2);
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
}

export interface RowMenuDeps {
  busy: string;
  onOpenInstall: (svc: ServiceStatus) => void;
  onOpenMailpit: () => void;
  onOpenPortEdit: (svc: ServiceStatus) => void;
  onCopyAddress: (port: number) => void;
  onAssignFreePort: (svc: ServiceStatus) => void;
  onRequestKill: (svcName: string, owner: PortOwner) => void;
}

export function buildRowMenuItems(
  svc: ServiceStatus,
  owner: PortOwner | undefined,
  displayPort: number,
  deps: RowMenuDeps,
): UiMenuItem[] {
  const items: UiMenuItem[] = [];
  if (svc.status === 'missing') {
    items.push({
      id: 'install',
      label: 'Install runtime…',
      icon: 'download',
      disabled: deps.busy !== '',
      onSelect: () => deps.onOpenInstall(svc),
    });
  }
  if (svc.id === 'mailpit') {
    items.push({
      id: 'mailpit',
      label: 'Open inbox',
      icon: 'mail',
      onSelect: deps.onOpenMailpit,
    });
  }
  items.push({
    id: 'edit-port',
    label: 'Edit port',
    icon: 'sliders',
    disabled: deps.busy !== '',
    onSelect: () => deps.onOpenPortEdit(svc),
  });
  if (displayPort > 0) {
    items.push({
      id: 'copy-addr',
      label: `Copy 127.0.0.1:${displayPort}`,
      icon: 'copy',
      onSelect: () => deps.onCopyAddress(displayPort),
    });
  }
  if (svc.status === 'conflict') {
    items.push(
      { kind: 'separator', id: 'sep-conflict' },
      {
        id: 'free-port',
        label: 'Assign free port',
        icon: 'zap',
        disabled: deps.busy !== '',
        onSelect: () => deps.onAssignFreePort(svc),
      },
    );
    if (owner && !owner.isSelf) {
      items.push({
        id: 'kill-pid',
        label: `Stop PID ${owner.pid}`,
        icon: 'stop',
        danger: true,
        disabled: deps.busy !== '',
        onSelect: () => deps.onRequestKill(svc.name, owner),
      });
    }
  }
  return items;
}
