import * as wailsShell from '../../bindings/github.com/dev0hq/dev0/internal/app/shellapi';
import { invoke } from './invoke';

export interface MCPAuditEntry {
  id: string;
  time: string;
  tool: string;
  mode: string;
  status: string;
  summary: string;
}

export interface MCPPendingWrite {
  id: string;
  tool: string;
  argsJSON: string;
  createdAt: string;
  isProd?: boolean;
}

export interface MCPHubStatus {
  running: boolean;
  url: string;
  port?: number;
  mode: string;
  tokenPreview: string;
  auditCount: number;
  pendingCount: number;
  error?: string;
}

export type MCPClientKind = 'claude' | 'cursor' | 'vscode';

const EMPTY_STATUS: MCPHubStatus = {
  running: false,
  url: '',
  port: 0,
  mode: 'read-only',
  tokenPreview: '',
  auditCount: 0,
  pendingCount: 0,
};

export const mcpApi = {
  getMCPHubStatus: () =>
    invoke<MCPHubStatus>(
      'ShellAPI',
      'GetMCPHubStatus',
      () => wailsShell.GetMCPHubStatus(),
      () => ({ ...EMPTY_STATUS }),
    ),
  startMCPLoopbackServer: (mode: 'read-only' | 'interactive-write') =>
    invoke<[MCPHubStatus, string]>('ShellAPI', 'StartMCPLoopbackServer', () => wailsShell.StartMCPLoopbackServer(mode)),
  startMCPLoopbackServerOnPort: (mode: 'read-only' | 'interactive-write', port: number) =>
    invoke<[MCPHubStatus, string]>('ShellAPI', 'StartMCPLoopbackServerOnPort', () =>
      wailsShell.StartMCPLoopbackServerOnPort(mode, port),
    ),
  stopMCPLoopbackServer: () =>
    invoke<void>(
      'ShellAPI',
      'StopMCPLoopbackServer',
      () => wailsShell.StopMCPLoopbackServer(),
      () => undefined,
    ),
  listMCPAuditLog: () =>
    invoke<MCPAuditEntry[]>(
      'ShellAPI',
      'ListMCPAuditLog',
      () => wailsShell.ListMCPAuditLog(),
      () => [],
    ),
  listPendingMCPWrites: () =>
    invoke<MCPPendingWrite[]>(
      'ShellAPI',
      'ListPendingMCPWrites',
      () => wailsShell.ListPendingMCPWrites(),
      () => [],
    ),
  resolveMCPWrite: (id: string, approve: boolean) =>
    invoke<void>('ShellAPI', 'ResolveMCPWrite', () => wailsShell.ResolveMCPWrite(id, approve)),
};

export function buildMcpClientJson(client: MCPClientKind, url: string, token: string): string {
  const endpoint = url || 'http://127.0.0.1:0/mcp';
  const bearer = token || '<SESSION_BEARER_TOKEN>';
  if (client === 'vscode') {
    return JSON.stringify(
      {
        servers: {
          dev0: {
            type: 'http',
            url: endpoint,
            headers: {
              Authorization: `Bearer ${bearer}`,
            },
          },
        },
      },
      null,
      2,
    );
  }
  if (client === 'cursor') {
    return JSON.stringify(
      {
        mcpServers: {
          dev0: {
            url: endpoint,
            headers: {
              Authorization: `Bearer ${bearer}`,
            },
          },
        },
      },
      null,
      2,
    );
  }
  // Claude Desktop (Streamable HTTP / mcp-remote bridge)
  return JSON.stringify(
    {
      mcpServers: {
        dev0: {
          url: endpoint,
          headers: {
            Authorization: `Bearer ${bearer}`,
          },
        },
      },
    },
    null,
    2,
  );
}
