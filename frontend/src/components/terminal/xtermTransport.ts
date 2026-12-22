import { Events, Stream, type WailsSocket } from '@wailsio/runtime';
import type { IDisposable, Terminal } from '@xterm/xterm';
import { encodeFrame, FRAME_CTRL, FRAME_DATA, stripControlSeqs, textDecoder, textEncoder } from './xtermHelpers';

export interface XTermTransportOptions {
  term: Terminal;
  streamName: string;
  streamOpen?: Record<string, unknown>;
  dataEvent: string;
  exitEvent: string;
  onStart: (cols: number, rows: number) => Promise<void>;
  onInput: (data: string) => void;
  onResize: (cols: number, rows: number) => void;
  onClose: () => void;
  onStreamError?: (message: string) => void;
  onStateChange: (state: 'connecting' | 'connected' | 'error' | 'closed', statusText: string) => void;
}

export interface XTermTransportHandle {
  sendData: (text: string) => void;
  sendResize: (cols: number, rows: number) => void;
  dispose: () => void;
}

export function connectXTermTransport(opts: XTermTransportOptions): XTermTransportHandle {
  const { term, streamName, streamOpen, dataEvent, exitEvent } = opts;
  let destroyed = false;
  let started = false;
  let usedStream = false;
  let usedEvents = false;
  let socket: WailsSocket | WebSocket | null = null;
  let dataDisposable: IDisposable | null = null;
  let offData: (() => void) | null = null;
  let offExit: (() => void) | null = null;

  function sendCtrl(msg: Record<string, unknown>) {
    if (!socket || socket.readyState !== socket.OPEN) return;
    socket.send(encodeFrame(FRAME_CTRL, textEncoder.encode(JSON.stringify(msg))));
  }

  function sendData(text: string) {
    if (destroyed || !text) return;
    if (usedStream && socket && socket.readyState === socket.OPEN) {
      socket.send(encodeFrame(FRAME_DATA, textEncoder.encode(text)));
    } else if (usedEvents) {
      opts.onInput(text);
    }
  }

  function sendResize(cols: number, rows: number) {
    if (destroyed) return;
    if (usedStream && socket && socket.readyState === socket.OPEN) {
      sendCtrl({ type: 'resize', cols, rows });
    } else if (usedEvents) {
      opts.onResize(cols, rows);
    }
  }

  opts.onStateChange('connecting', 'Connecting…');

  if (streamName && streamOpen) {
    usedStream = true;
    const ws = Stream(streamName);
    ws.binaryType = 'arraybuffer';
    socket = ws;

    ws.onopen = () => {
      if (destroyed) {
        ws.close();
        return;
      }
      sendCtrl({ type: 'open', ...streamOpen, cols: term.cols, rows: term.rows });
    };

    ws.onmessage = (ev) => {
      if (destroyed || !(ev.data instanceof ArrayBuffer)) return;
      const bytes = new Uint8Array(ev.data);
      if (bytes.byteLength === 0) return;
      if (bytes[0] === FRAME_DATA) {
        term.write(bytes.subarray(1));
        return;
      }
      if (bytes[0] === FRAME_CTRL) {
        let ctrl: { type?: string; code?: number; message?: string };
        try {
          ctrl = JSON.parse(textDecoder.decode(bytes.subarray(1)));
        } catch {
          return;
        }
        if (ctrl.type === 'ready') {
          started = true;
          opts.onStateChange('connected', 'Connected');
        } else if (ctrl.type === 'exit') {
          started = false;
          const cleanErr = ctrl.message ? stripControlSeqs(ctrl.message) : '';
          const msg = cleanErr ? `Exited: ${cleanErr}` : `Session ended (code ${ctrl.code ?? 0})`;
          opts.onStateChange(ctrl.message ? 'error' : 'closed', msg);
          term.writeln(`\r\n[${msg}]`);
        } else if (ctrl.type === 'error') {
          started = false;
          const rawMsg = ctrl.message || 'stream error';
          opts.onStreamError?.(rawMsg);
          const msg = `Error: ${stripControlSeqs(rawMsg)}`;
          opts.onStateChange('error', msg);
          term.writeln(msg);
        }
      }
    };

    ws.onerror = () => {
      if (destroyed || started) return;
      opts.onStateChange('error', 'Stream connection error');
    };

    dataDisposable = term.onData((data) => sendData(data));
  } else {
    usedEvents = true;
    offData = Events.On(dataEvent, (event) => {
      if (destroyed) return;
      const chunk = typeof event.data === 'string' ? event.data : String(event.data ?? '');
      term.write(chunk);
    });
    offExit = Events.On(exitEvent, (event) => {
      if (destroyed) return;
      const payload = (event.data ?? {}) as { code?: number; err?: string };
      const cleanErr = payload?.err ? stripControlSeqs(String(payload.err)) : '';
      const msg = cleanErr ? `Exited: ${cleanErr}` : `Session ended (code ${payload?.code ?? 0})`;
      opts.onStateChange(payload?.err ? 'error' : 'closed', msg);
      term.writeln(`\r\n[${msg}]`);
    });
    dataDisposable = term.onData((data) => sendData(data));

    void opts
      .onStart(term.cols, term.rows)
      .then(() => {
        if (destroyed) {
          opts.onClose();
          return;
        }
        started = true;
        opts.onStateChange('connected', 'Connected');
      })
      .catch((err) => {
        if (destroyed) return;
        const msg = `Error: ${stripControlSeqs(String(err))}`;
        opts.onStateChange('error', msg);
        term.writeln(msg);
      });
  }

  return {
    sendData,
    sendResize,
    dispose() {
      destroyed = true;
      dataDisposable?.dispose();
      dataDisposable = null;
      if (usedStream && socket) {
        try {
          if (socket.readyState === socket.OPEN) sendCtrl({ type: 'close' });
          socket.close();
        } catch {
          // Ignore teardown socket errors.
        }
        socket = null;
      }
      if (offData) offData();
      else if (usedEvents) Events.Off(dataEvent);
      if (offExit) offExit();
      else if (usedEvents) Events.Off(exitEvent);
      if (started && !usedStream) {
        started = false;
        opts.onClose();
      }
    },
  };
}
