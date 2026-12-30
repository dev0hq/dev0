import type { UiMenuItem } from '../../components/ui';
import type { WorkspaceInspection } from './api';

export interface WorkspaceTrustMeta {
  tone: 'ok' | 'warn' | 'err' | 'off';
  label: string;
  badgeClass: string;
}

export interface WorkspacePrimaryAction {
  label: string;
  icon: string;
  loading: boolean;
  run: () => void;
}

export function getWorkspaceTrustMeta(inspection: WorkspaceInspection): WorkspaceTrustMeta {
  if (!inspection.hasManifest) {
    return { tone: 'off', label: 'No manifest', badgeClass: 'badge off' };
  }
  if (inspection.trust.trusted) {
    return { tone: 'ok', label: 'Trusted', badgeClass: 'badge ok' };
  }
  if (inspection.trust.approvedSha256) {
    return { tone: 'err', label: 'Digest changed', badgeClass: 'badge err' };
  }
  return { tone: 'warn', label: 'Untrusted', badgeClass: 'badge warn' };
}

export function getWorkspacePrimaryAction(
  inspection: WorkspaceInspection,
  isActive: boolean,
  hasOtherActive: boolean,
  busyAction: string,
  onLifecycle: (action: 'up' | 'down' | 'switch') => void,
  onConfirm: (action: 'trust' | 'revoke' | 'migrate') => void,
): WorkspacePrimaryAction | null {
  if (!inspection.hasManifest) return null;
  if (!inspection.trust.trusted) {
    return {
      label: 'Approve trust',
      icon: 'shield',
      loading: busyAction === 'trust',
      run: () => onConfirm('trust'),
    };
  }
  if (isActive) {
    return {
      label: 'Down',
      icon: 'stop',
      loading: busyAction === 'down',
      run: () => onLifecycle('down'),
    };
  }
  if (hasOtherActive) {
    return {
      label: 'Switch',
      icon: 'layers',
      loading: busyAction === 'switch',
      run: () => onLifecycle('switch'),
    };
  }
  return {
    label: 'Up',
    icon: 'play',
    loading: busyAction === 'up',
    run: () => onLifecycle('up'),
  };
}

export function buildWorkspaceOverflowItems(
  inspection: WorkspaceInspection,
  isActive: boolean,
  busyAction: string,
  callbacks: {
    onLifecycle: (action: 'up' | 'down' | 'switch') => void;
    onConfirm: (action: 'trust' | 'revoke' | 'migrate') => void;
    onGenerateLock: (portable?: boolean) => void;
    onOpenVault: () => void;
  },
): UiMenuItem[] {
  if (!inspection.hasManifest) return [];
  const items: UiMenuItem[] = [
    {
      id: 'up',
      label: 'Up',
      icon: 'play',
      disabled: Boolean(busyAction) || !inspection.trust.trusted,
      onSelect: () => callbacks.onLifecycle('up'),
    },
    {
      id: 'switch',
      label: 'Switch active',
      icon: 'layers',
      disabled: Boolean(busyAction) || !inspection.trust.trusted || isActive,
      onSelect: () => callbacks.onLifecycle('switch'),
    },
    {
      id: 'down',
      label: 'Down',
      icon: 'stop',
      disabled: Boolean(busyAction),
      onSelect: () => callbacks.onLifecycle('down'),
    },
    { kind: 'separator', id: 'sep-lock' },
    {
      id: 'lock',
      label: 'Generate .dev0.lock',
      icon: 'lock',
      shortcut: 'L',
      disabled: Boolean(busyAction),
      onSelect: () => callbacks.onGenerateLock(false),
    },
    {
      id: 'lock-portable',
      label: 'Generate portable lockfile',
      icon: 'lock',
      disabled: Boolean(busyAction),
      onSelect: () => callbacks.onGenerateLock(true),
    },
    {
      id: 'vault',
      label: 'Vault (.dev0.vault)…',
      icon: 'key',
      disabled: Boolean(busyAction),
      onSelect: callbacks.onOpenVault,
    },
  ];
  if (inspection.needsMigration) {
    items.push({
      id: 'migrate',
      label: 'Migrate v3 → v4',
      icon: 'refresh',
      disabled: Boolean(busyAction),
      onSelect: () => callbacks.onConfirm('migrate'),
    });
  }
  if (inspection.trust.approvedSha256 || inspection.trust.trusted) {
    items.push(
      { kind: 'separator', id: 'sep-danger' },
      {
        id: 'revoke',
        label: 'Revoke trust',
        icon: 'shield',
        danger: true,
        disabled: Boolean(busyAction),
        onSelect: () => callbacks.onConfirm('revoke'),
      },
    );
  }
  return items;
}

export function shortHash(sha?: string): string {
  if (!sha) return '—';
  return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
}
