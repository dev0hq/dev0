import { copyText } from '../../lib/ui';
import { terminalApi } from '../../modules/terminal/api';
import type { ExecResult } from '../../lib/types';
import { formatOutputPreview, stripHistoryOutputs } from './terminalHelpers';

export interface RunnerStateDeps {
  rememberCustomDir: (dir: string) => void;
  onLog: (source: string, level: string, message: string) => void;
}

export function createTerminalRunnerState(deps: RunnerStateDeps) {
  let runnerWorkDir = $state('.');
  let command = $state('');
  let output = $state('Ready. Run shell commands rooted at any project directory.');
  let lastExit = $state.raw<{ exitCode: number; durationMs: number; command: string } | null>(null);
  let running = $state(false);
  let history = $state.raw<ExecResult[]>([]);
  let historyError = $state('');
  let historyPreview = $state(false);
  let historyPreviewLoading = $state(false);
  let historyIdx = $state(-1);
  let commandDraftBeforeHistory = $state('');

  async function loadHistory(includeOutput = historyPreview) {
    try {
      historyError = '';
      if (includeOutput) {
        historyPreviewLoading = true;
        history = await terminalApi.localCommandHistoryWithPreview(true);
      } else {
        history = stripHistoryOutputs(await terminalApi.localCommandHistory());
      }
    } catch (err) {
      historyError = String(err);
      deps.onLog('terminal', 'err', `Failed to load command history: ${historyError}`);
    } finally {
      if (includeOutput) historyPreviewLoading = false;
    }
  }

  async function toggleHistoryPreview() {
    historyPreview = !historyPreview;
    await loadHistory(historyPreview);
  }

  function selectHistoryItem(item: ExecResult) {
    if (item.workDir) {
      deps.rememberCustomDir(item.workDir);
      runnerWorkDir = item.workDir;
    }
    command = item.command;
    historyIdx = -1;
  }

  async function runCmd() {
    if (!command.trim() || running) return;
    running = true;
    const cmdText = command;
    historyIdx = -1;
    try {
      const res = await terminalApi.runLocalCommand(runnerWorkDir, cmdText);
      lastExit = { exitCode: res.exitCode, durationMs: res.durationMs, command: res.command };
      output = `$ ${res.command}\n${formatOutputPreview(res.output || '(no output)')}\n[exit ${res.exitCode} in ${res.durationMs} ms]`;
      command = '';
      await loadHistory();
    } catch (err) {
      lastExit = { exitCode: 1, durationMs: 0, command: cmdText };
      output = String(err);
      deps.onLog('terminal', 'err', String(err));
    } finally {
      running = false;
    }
  }

  async function copyOutput() {
    const ok = await copyText(output);
    deps.onLog('terminal', ok ? 'ok' : 'warn', ok ? 'Copied runner output.' : 'Clipboard write failed.');
  }

  function clearOutput() {
    output = '';
    lastExit = null;
  }

  function handleCommandKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      void runCmd();
      return;
    }
    if (e.key === 'ArrowUp' && history.length > 0) {
      e.preventDefault();
      if (historyIdx === -1) {
        commandDraftBeforeHistory = command;
        historyIdx = 0;
      } else if (historyIdx < history.length - 1) {
        historyIdx += 1;
      }
      command = history[historyIdx]?.command ?? command;
      return;
    }
    if (e.key === 'ArrowDown' && historyIdx !== -1) {
      e.preventDefault();
      if (historyIdx === 0) {
        historyIdx = -1;
        command = commandDraftBeforeHistory;
      } else {
        historyIdx -= 1;
        command = history[historyIdx]?.command ?? '';
      }
    }
  }

  return {
    get runnerWorkDir() {
      return runnerWorkDir;
    },
    set runnerWorkDir(v: string) {
      runnerWorkDir = v;
    },
    get command() {
      return command;
    },
    set command(v: string) {
      command = v;
    },
    get output() {
      return output;
    },
    get lastExit() {
      return lastExit;
    },
    get running() {
      return running;
    },
    get history() {
      return history;
    },
    get historyError() {
      return historyError;
    },
    get historyPreview() {
      return historyPreview;
    },
    get historyPreviewLoading() {
      return historyPreviewLoading;
    },
    loadHistory,
    toggleHistoryPreview,
    selectHistoryItem,
    runCmd,
    copyOutput,
    clearOutput,
    handleCommandKeydown,
  };
}
