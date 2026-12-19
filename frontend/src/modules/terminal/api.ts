import * as wailsTerminal from '../../../wailsjs/go/app/TerminalAPI';
import { invoke } from '../../lib/invoke';
import type { ExecResult } from '../../lib/types';

export const terminalApi = {
  runLocalCommand: (workDir: string, cmd: string) => invoke<ExecResult>('TerminalAPI', 'RunLocalCommand', () => wailsTerminal.RunLocalCommand(workDir, cmd)),
  localCommandHistory: () => invoke<ExecResult[]>('TerminalAPI', 'LocalCommandHistory', () => wailsTerminal.LocalCommandHistory(), () => []),
  startLocalPTY: (sessionId: string, workDir: string, cols: number, rows: number) =>
    invoke<void>('TerminalAPI', 'StartLocalPTY', () => wailsTerminal.StartLocalPTY(sessionId, workDir, cols, rows)),
  writeLocalPTY: (sessionId: string, data: string) => invoke<void>('TerminalAPI', 'WriteLocalPTY', () => wailsTerminal.WriteLocalPTY(sessionId, data)),
  resizeLocalPTY: (sessionId: string, cols: number, rows: number) =>
    invoke<void>('TerminalAPI', 'ResizeLocalPTY', () => wailsTerminal.ResizeLocalPTY(sessionId, cols, rows)),
  closeLocalPTY: (sessionId: string) => invoke<void>('TerminalAPI', 'CloseLocalPTY', () => wailsTerminal.CloseLocalPTY(sessionId), () => undefined),
};
