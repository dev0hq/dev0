import { Annotation, Compartment, EditorState, Prec, RangeSetBuilder, type Extension } from '@codemirror/state';
import {
  Decoration,
  EditorView,
  ViewPlugin,
  drawSelection,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers as lineNumbersExt,
  placeholder as placeholderExt,
  type DecorationSet,
  type KeyBinding,
  type ViewUpdate,
} from '@codemirror/view';
import { HighlightStyle, StreamLanguage, bracketMatching, syntaxHighlighting } from '@codemirror/language';
import { autocompletion, completionKeymap } from '@codemirror/autocomplete';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search';
import { tags as t } from '@lezer/highlight';

export type CodeEditorLang = 'env' | 'sql' | 'json' | 'conf' | 'diff' | 'text';

const externalSyncAnnotation = Annotation.define<boolean>();

const NGINX_KEYWORDS = new Set([
  'server',
  'location',
  'listen',
  'server_name',
  'root',
  'index',
  'proxy_pass',
  'proxy_set_header',
  'proxy_http_version',
  'proxy_read_timeout',
  'proxy_connect_timeout',
  'proxy_send_timeout',
  'proxy_buffering',
  'proxy_redirect',
  'include',
  'ssl_certificate',
  'ssl_certificate_key',
  'ssl_protocols',
  'ssl_ciphers',
  'ssl_prefer_server_ciphers',
  'error_log',
  'access_log',
  'try_files',
  'return',
  'rewrite',
  'upstream',
  'http',
  'events',
  'worker_processes',
  'worker_connections',
  'fastcgi_pass',
  'fastcgi_index',
  'fastcgi_param',
  'fastcgi_split_path_info',
  'add_header',
  'if',
  'set',
  'deny',
  'allow',
  'autoindex',
  'client_max_body_size',
  'gzip',
  'gzip_types',
  'keepalive_timeout',
  'default_type',
  'types',
  'map',
  'log_format',
  'expires',
  'alias',
  'error_page',
  'sendfile',
]);

const NGINX_ATOMS = new Set([
  'on',
  'off',
  'http2',
  'ssl',
  'default_server',
  'always',
  'permanent',
  'redirect',
  'break',
  'last',
  'all',
  'warn',
  'error',
  'info',
  'notice',
]);

interface EnvState {
  inValue: boolean;
  quote: string | null;
}

const envLanguage = StreamLanguage.define<EnvState>({
  name: 'env',
  startState: () => ({ inValue: false, quote: null }),
  token(stream, state) {
    if (stream.sol() && !state.quote) {
      state.inValue = false;
    }

    if (state.quote) {
      while (!stream.eol()) {
        const ch = stream.next();
        if (ch === '\\' && state.quote === '"') {
          stream.next();
          continue;
        }
        if (ch === '$' && state.quote === '"' && stream.match(/^\{[^}]*\}/)) {
          return 'string';
        }
        if (ch === state.quote) {
          state.quote = null;
          break;
        }
      }
      return 'string';
    }

    if (!state.inValue) {
      if (stream.eatSpace()) return null;
      if (stream.peek() === '#') {
        stream.skipToEnd();
        return 'comment';
      }
      if (stream.sol() && stream.match(/^export(?=\s)/)) {
        return 'keyword';
      }
      if (stream.eat('=')) {
        state.inValue = true;
        return 'operator';
      }
      if (stream.match(/^[A-Za-z_][A-Za-z0-9_.-]*/)) {
        return 'variableName';
      }
      stream.next();
      return null;
    }

    if (stream.eatSpace()) return null;
    const ch = stream.peek();
    if (ch === '#') {
      stream.skipToEnd();
      return 'comment';
    }
    if (ch === '"' || ch === "'") {
      state.quote = stream.next() ?? null;
      while (!stream.eol()) {
        const next = stream.next();
        if (next === '\\' && state.quote === '"') {
          stream.next();
          continue;
        }
        if (next === state.quote) {
          state.quote = null;
          break;
        }
      }
      return 'string';
    }
    if (stream.match(/^\$\{[A-Za-z_][A-Za-z0-9_]*\}/)) {
      return 'variableName';
    }
    if (stream.match(/^(?:true|false|null)(?=\s|$|#)/i)) {
      return 'bool';
    }
    if (stream.match(/^-?\d+(?:\.\d+)?(?=\s|$|#)/)) {
      return 'number';
    }
    if (stream.match(/^[^\s#$]+/)) {
      return 'string';
    }
    stream.next();
    return 'string';
  },
});

const confLanguage = StreamLanguage.define({
  name: 'conf',
  startState: () => ({}),
  token(stream) {
    if (stream.eatSpace()) return null;
    if (stream.peek() === '#') {
      stream.skipToEnd();
      return 'comment';
    }
    const ch = stream.peek();
    if (ch === '"' || ch === "'") {
      const quote = stream.next();
      while (!stream.eol()) {
        const next = stream.next();
        if (next === '\\') {
          stream.next();
          continue;
        }
        if (next === quote) break;
      }
      return 'string';
    }
    if (stream.match(/^\$[A-Za-z_][A-Za-z0-9_]*/)) {
      return 'variableName';
    }
    if (stream.match(/^[{};=]/)) {
      return 'punctuation';
    }
    if (stream.match(/^\d+(?:\.\d+)+/)) {
      return 'number';
    }
    if (stream.match(/^\d+[kmgsmhd]?/i)) {
      return 'number';
    }
    if (stream.match(/^[A-Za-z_][A-Za-z0-9_-]*/)) {
      const word = stream.current().toLowerCase();
      if (NGINX_KEYWORDS.has(word)) return 'keyword';
      if (NGINX_ATOMS.has(word)) return 'atom';
      return null;
    }
    stream.next();
    return null;
  },
});

const diffAddDeco = Decoration.line({ class: 'cm-diff-add' });
const diffDelDeco = Decoration.line({ class: 'cm-diff-del' });
const diffHunkDeco = Decoration.line({ class: 'cm-diff-hunk' });
const diffMetaDeco = Decoration.line({ class: 'cm-diff-meta' });

function buildDiffDecorations(view: EditorView): DecorationSet {
  const builder = new RangeSetBuilder<Decoration>();
  let lastLineFrom = -1;
  for (const { from, to } of view.visibleRanges) {
    let pos = from;
    while (pos <= to) {
      const line = view.state.doc.lineAt(pos);
      if (line.from !== lastLineFrom) {
        lastLineFrom = line.from;
        const text = line.text;
        if (text.startsWith('@@')) {
          builder.add(line.from, line.from, diffHunkDeco);
        } else if (
          text.startsWith('+++') ||
          text.startsWith('---') ||
          text.startsWith('diff --git') ||
          text.startsWith('index ') ||
          text.startsWith('new file mode') ||
          text.startsWith('deleted file mode')
        ) {
          builder.add(line.from, line.from, diffMetaDeco);
        } else if (text.startsWith('+')) {
          builder.add(line.from, line.from, diffAddDeco);
        } else if (text.startsWith('-')) {
          builder.add(line.from, line.from, diffDelDeco);
        }
      }
      if (line.to >= to) break;
      pos = line.to + 1;
    }
  }
  return builder.finish();
}

const diffLanguage = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.decorations = buildDiffDecorations(view);
    }
    update(update: ViewUpdate) {
      if (update.docChanged || update.viewportChanged) {
        this.decorations = buildDiffDecorations(update.view);
      }
    }
  },
  {
    decorations: (v) => v.decorations,
  },
);

function syncLanguageExtension(lang: CodeEditorLang): Extension {
  switch (lang) {
    case 'env':
      return envLanguage;
    case 'conf':
      return confLanguage;
    case 'diff':
      return diffLanguage;
    default:
      return [];
  }
}

export async function loadLanguageExtension(
  lang: CodeEditorLang,
  sqlSchema?: Record<string, string[]>,
): Promise<Extension> {
  switch (lang) {
    case 'sql': {
      const { sql } = await import('@codemirror/lang-sql');
      return [sql(sqlSchema ? { schema: sqlSchema } : undefined), autocompletion({ activateOnTyping: true })];
    }
    case 'json': {
      const { json } = await import('@codemirror/lang-json');
      return json();
    }
    default:
      return syncLanguageExtension(lang);
  }
}

const workbenchHighlightStyle = HighlightStyle.define([
  {
    tag: [t.keyword, t.controlKeyword, t.operatorKeyword, t.definitionKeyword, t.moduleKeyword, t.modifier],
    color: 'var(--accent)',
    fontWeight: '600',
  },
  {
    tag: [t.string, t.special(t.string), t.attributeValue, t.docString],
    color: 'var(--teal)',
  },
  {
    tag: [t.number, t.integer, t.float, t.bool, t.null, t.atom],
    color: 'color-mix(in srgb, var(--accent) 85%, var(--text))',
  },
  {
    tag: [t.propertyName, t.attributeName],
    color: 'color-mix(in srgb, var(--teal) 60%, var(--text))',
  },
  {
    tag: [t.variableName, t.definition(t.variableName)],
    color: 'var(--text)',
  },
  {
    tag: [t.typeName, t.className, t.namespace],
    color: 'color-mix(in srgb, var(--accent) 65%, var(--teal))',
  },
  {
    tag: [t.comment, t.lineComment, t.blockComment],
    color: 'var(--muted)',
    fontStyle: 'italic',
  },
  {
    tag: [t.operator, t.punctuation, t.separator, t.brace, t.squareBracket, t.paren],
    color: 'var(--text-2)',
  },
  {
    tag: t.invalid,
    color: 'var(--red)',
    textDecoration: 'underline',
  },
]);

const workbenchTheme = EditorView.theme({
  '&': {
    backgroundColor: 'var(--bg-deep)',
    color: 'var(--text)',
    fontFamily: 'var(--font-mono)',
    fontSize: '0.8571rem',
    lineHeight: '1.5',
    height: '100%',
    minHeight: '0',
  },
  '&.cm-focused': {
    outline: 'none',
  },
  '.cm-scroller': {
    fontFamily: 'var(--font-mono)',
    lineHeight: '1.5',
    overflow: 'auto',
  },
  '.cm-content': {
    padding: '10px 0',
    caretColor: 'var(--accent)',
  },
  '.cm-line': {
    padding: '0 12px',
  },
  '.cm-placeholder': {
    color: 'var(--muted)',
  },
  '.cm-cursor, .cm-dropCursor': {
    borderLeftColor: 'var(--accent)',
  },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection':
    {
      backgroundColor: 'color-mix(in srgb, var(--accent) 26%, transparent)',
    },
  '.cm-activeLine': {
    backgroundColor: 'color-mix(in srgb, var(--surface) 60%, transparent)',
  },
  '.cm-gutters': {
    backgroundColor: 'var(--bg-deep)',
    color: 'var(--muted)',
    borderRight: '1px solid var(--border)',
    fontSize: '0.7857rem',
    userSelect: 'none',
  },
  '.cm-lineNumbers .cm-gutterElement': {
    padding: '0 10px 0 8px',
    minWidth: '34px',
  },
  '.cm-activeLineGutter': {
    backgroundColor: 'color-mix(in srgb, var(--surface) 60%, transparent)',
    color: 'var(--text-2)',
  },
  '.cm-matchingBracket, .cm-nonmatchingBracket': {
    backgroundColor: 'var(--accent-bg)',
    outline: '1px solid var(--accent-border)',
  },
  '.cm-selectionMatch': {
    backgroundColor: 'color-mix(in srgb, var(--accent) 18%, transparent)',
  },
  '.cm-searchMatch': {
    backgroundColor: 'color-mix(in srgb, var(--accent) 24%, transparent)',
    outline: '1px solid var(--accent-border)',
  },
  '.cm-searchMatch.cm-searchMatch-selected': {
    backgroundColor: 'color-mix(in srgb, var(--accent) 42%, transparent)',
    outline: '1px solid var(--accent)',
  },
  '.cm-diff-add': {
    backgroundColor: 'var(--teal-bg)',
    color: 'var(--teal)',
  },
  '.cm-diff-del': {
    backgroundColor: 'var(--red-bg)',
    color: 'var(--red)',
  },
  '.cm-diff-hunk': {
    backgroundColor: 'var(--surface)',
    color: 'var(--accent)',
  },
  '.cm-diff-meta': {
    color: 'var(--muted)',
    fontWeight: '600',
  },
  '.cm-panels': {
    backgroundColor: 'var(--bg-ctx)',
    color: 'var(--text)',
    borderTop: '1px solid var(--border)',
    borderBottom: '1px solid var(--border)',
    fontFamily: 'var(--font-ui)',
  },
  '.cm-panels.cm-panels-top': {
    borderTop: 'none',
  },
  '.cm-panels.cm-panels-bottom': {
    borderBottom: 'none',
  },
  '.cm-search': {
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    gap: '6px',
    padding: '6px 10px',
    fontSize: '0.8571rem',
  },
  '.cm-search label': {
    display: 'inline-flex',
    alignItems: 'center',
    gap: '4px',
    color: 'var(--text-2)',
    fontSize: '0.7857rem',
  },
  '.cm-search input[type="checkbox"]': {
    margin: '0',
    accentColor: 'var(--accent)',
  },
  '.cm-textfield': {
    height: 'var(--input-h-sm)',
    padding: '0 8px',
    borderRadius: 'var(--radius-sm)',
    border: '1px solid var(--border-strong)',
    backgroundColor: 'var(--bg-deep)',
    color: 'var(--text)',
    fontFamily: 'var(--font-mono)',
    fontSize: '0.8571rem',
  },
  '.cm-textfield:focus-visible': {
    outline: 'none',
    borderColor: 'var(--accent)',
    boxShadow: 'var(--focus-ring)',
  },
  '.cm-button': {
    height: 'var(--btn-h-sm)',
    padding: '0 8px',
    borderRadius: 'var(--radius-sm)',
    border: '1px solid var(--border-strong)',
    backgroundImage: 'none',
    backgroundColor: 'var(--surface)',
    color: 'var(--text)',
    fontFamily: 'var(--font-ui)',
    fontSize: '0.7857rem',
    fontWeight: '500',
    cursor: 'pointer',
  },
  '.cm-button:hover': {
    backgroundColor: 'var(--surface-hover)',
  },
  '.cm-panel.cm-search [name="close"]': {
    position: 'static',
    marginLeft: 'auto',
    padding: '0 6px',
    height: 'var(--btn-h-sm)',
    borderRadius: 'var(--radius-sm)',
    border: '1px solid transparent',
    backgroundColor: 'transparent',
    color: 'var(--muted)',
    fontSize: '1rem',
    lineHeight: '1',
    cursor: 'pointer',
  },
  '.cm-panel.cm-search [name="close"]:hover': {
    backgroundColor: 'var(--surface-2)',
    color: 'var(--text)',
  },
  '.cm-tooltip': {
    backgroundColor: 'var(--surface)',
    border: '1px solid var(--border-strong)',
    borderRadius: 'var(--radius-md)',
    color: 'var(--text)',
    boxShadow: 'var(--shadow-sm)',
    zIndex: 'var(--z-floating)',
  },
  '.cm-tooltip-autocomplete > ul > li': {
    fontFamily: 'var(--font-mono)',
    fontSize: '0.8571rem',
    padding: '3px 8px',
    color: 'var(--text-2)',
  },
  '.cm-tooltip-autocomplete > ul > li[aria-selected]': {
    backgroundColor: 'var(--surface-2)',
    color: 'var(--accent)',
  },
});

function buildShortcutExtension(
  runHandler: (() => void) | undefined,
  saveHandler: (() => void) | undefined,
  isReadOnly: boolean,
): Extension {
  const bindings: KeyBinding[] = [];
  if (runHandler) {
    bindings.push({
      key: 'Mod-Enter',
      preventDefault: true,
      run: () => {
        runHandler();
        return true;
      },
    });
  }
  if (saveHandler) {
    bindings.push({
      key: 'Mod-s',
      preventDefault: true,
      run: () => {
        saveHandler();
        return true;
      },
    });
  }
  const base: Extension[] = [];
  if (bindings.length > 0) base.push(Prec.highest(keymap.of(bindings)));
  if (!isReadOnly) base.push(keymap.of([indentWithTab]));
  return base;
}

function buildAriaExtension(label: string): Extension {
  return EditorView.contentAttributes.of({
    'aria-label': label,
    spellcheck: 'false',
    autocorrect: 'off',
    autocapitalize: 'off',
  });
}

export interface CodeEditorControllerOptions {
  hostEl: HTMLElement;
  value: string;
  lang: CodeEditorLang;
  readOnly: boolean;
  lineNumbers: boolean;
  placeholder: string;
  ariaLabel: string;
  sqlSchema?: Record<string, string[]>;
  onRun?: () => void;
  onSave?: () => void;
  onDocChange: (nextValue: string) => void;
}

export interface CodeEditorController {
  focus(): void;
  setValue(nextVal: string): void;
  setLanguage(lang: CodeEditorLang, sqlSchema?: Record<string, string[]>): void;
  setInteraction(readOnly: boolean, onRun?: () => void, onSave?: () => void): void;
  setLineNumbers(show: boolean): void;
  setPlaceholder(text: string): void;
  setAriaLabel(label: string): void;
  destroy(): void;
}

export function createCodeEditorController(options: CodeEditorControllerOptions): CodeEditorController {
  const langCompartment = new Compartment();
  const readOnlyCompartment = new Compartment();
  const lineNumbersCompartment = new Compartment();
  const placeholderCompartment = new Compartment();
  const ariaCompartment = new Compartment();
  const shortcutCompartment = new Compartment();

  let lastDocValue = options.value;
  let currentLang = options.lang;
  let langGeneration = 0;
  let destroyed = false;

  const state = EditorState.create({
    doc: options.value,
    extensions: [
      workbenchTheme,
      syntaxHighlighting(workbenchHighlightStyle),
      drawSelection(),
      bracketMatching(),
      highlightActiveLine(),
      highlightSelectionMatches(),
      history(),
      search({ top: true }),
      keymap.of([...completionKeymap, ...searchKeymap, ...historyKeymap, ...defaultKeymap]),
      langCompartment.of(syncLanguageExtension(options.lang)),
      readOnlyCompartment.of(EditorState.readOnly.of(options.readOnly)),
      lineNumbersCompartment.of(options.lineNumbers ? [lineNumbersExt(), highlightActiveLineGutter()] : []),
      placeholderCompartment.of(options.placeholder ? placeholderExt(options.placeholder) : []),
      ariaCompartment.of(buildAriaExtension(options.ariaLabel)),
      shortcutCompartment.of(buildShortcutExtension(options.onRun, options.onSave, options.readOnly)),
      EditorView.updateListener.of((update) => {
        if (destroyed || !update.docChanged) return;
        if (update.transactions.some((tr) => tr.annotation(externalSyncAnnotation))) return;
        const next = update.state.doc.toString();
        if (next === lastDocValue) return;
        lastDocValue = next;
        options.onDocChange(next);
      }),
    ],
  });

  const view = new EditorView({
    state,
    parent: options.hostEl,
  });

  function applyLanguage(lang: CodeEditorLang, sqlSchema?: Record<string, string[]>) {
    if (destroyed) return;
    const gen = ++langGeneration;
    const isAsyncLang = lang === 'sql' || lang === 'json';
    const langChanged = lang !== currentLang;
    currentLang = lang;

    if (!isAsyncLang) {
      view.dispatch({
        effects: langCompartment.reconfigure(syncLanguageExtension(lang)),
      });
      return;
    }

    if (langChanged) {
      view.dispatch({
        effects: langCompartment.reconfigure([]),
      });
    }

    void loadLanguageExtension(lang, sqlSchema)
      .then((ext) => {
        if (destroyed || gen !== langGeneration) return;
        view.dispatch({
          effects: langCompartment.reconfigure(ext),
        });
      })
      .catch(() => {
        // Leave plain text active if a lazy grammar chunk fails to load.
      });
  }

  if (options.lang === 'sql' || options.lang === 'json') {
    applyLanguage(options.lang, options.sqlSchema);
  }

  return {
    focus() {
      if (!destroyed) view.focus();
    },
    setValue(nextVal: string) {
      if (destroyed || nextVal === lastDocValue) return;
      const currentDoc = view.state.doc.toString();
      lastDocValue = nextVal;
      if (currentDoc === nextVal) return;
      view.dispatch({
        changes: { from: 0, to: currentDoc.length, insert: nextVal },
        annotations: [externalSyncAnnotation.of(true)],
      });
    },
    setLanguage(lang: CodeEditorLang, sqlSchema?: Record<string, string[]>) {
      applyLanguage(lang, sqlSchema);
    },
    setInteraction(readOnly: boolean, onRun?: () => void, onSave?: () => void) {
      if (destroyed) return;
      view.dispatch({
        effects: [
          readOnlyCompartment.reconfigure(EditorState.readOnly.of(readOnly)),
          shortcutCompartment.reconfigure(buildShortcutExtension(onRun, onSave, readOnly)),
        ],
      });
    },
    setLineNumbers(show: boolean) {
      if (destroyed) return;
      view.dispatch({
        effects: lineNumbersCompartment.reconfigure(show ? [lineNumbersExt(), highlightActiveLineGutter()] : []),
      });
    },
    setPlaceholder(text: string) {
      if (destroyed) return;
      view.dispatch({
        effects: placeholderCompartment.reconfigure(text ? placeholderExt(text) : []),
      });
    },
    setAriaLabel(label: string) {
      if (destroyed) return;
      view.dispatch({
        effects: ariaCompartment.reconfigure(buildAriaExtension(label)),
      });
    },
    destroy() {
      if (destroyed) return;
      destroyed = true;
      langGeneration += 1;
      view.destroy();
    },
  };
}
