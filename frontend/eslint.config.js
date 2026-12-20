import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import js from '@eslint/js';
import globals from 'globals';
import svelte from 'eslint-plugin-svelte';
import ts from 'typescript-eslint';
import svelteConfig from './svelte.config.js';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const modulesDir = path.join(__dirname, 'src', 'modules');
const moduleIds = fs
  .readdirSync(modulesDir, { withFileTypes: true })
  .filter((entry) => entry.isDirectory())
  .map((entry) => entry.name)
  .sort();

// Auto-generate per-module isolation rules so new modules are checked with zero config edits.
const moduleBoundaryConfigs = moduleIds.map((id) => {
  const otherPatterns = moduleIds
    .filter((other) => other !== id)
    .flatMap((other) => [`../${other}`, `../${other}/*`, `../${other}/**`, `**/modules/${other}/**`]);

  return {
    files: [`src/modules/${id}/**/*.{ts,js,svelte}`],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: otherPatterns,
              message: `Module "${id}" must not import directly from another feature module; share types/helpers via src/lib/ or shell events.`,
            },
          ],
        },
      ],
    },
  };
});

export default ts.config(
  {
    ignores: ['dist/**', 'bindings/**', 'node_modules/**', 'package-lock.json', 'package.json.md5'],
  },
  js.configs.recommended,
  ...ts.configs.recommended,
  ...svelte.configs['flat/recommended'],
  {
    languageOptions: {
      globals: {
        ...globals.browser,
        ...globals.es2022,
      },
    },
    rules: {
      // TypeScript / svelte-check handles undefined symbol checks strictly.
      'no-undef': 'off',
      // Prefer explicit `_` prefix for intentionally unused args/vars.
      '@typescript-eslint/no-unused-vars': [
        'error',
        { argsIgnorePattern: '^_', varsIgnorePattern: '^_', caughtErrorsIgnorePattern: '^_' },
      ],
      // Safety & Svelte 5 hygiene.
      'svelte/no-at-html-tags': 'error',
      // Internal Map/Set caches in views and App.svelte are intentionally non-reactive.
      'svelte/prefer-svelte-reactivity': 'off',
      'svelte/prefer-writable-derived': 'warn',
      'no-eval': 'error',
      'no-implied-eval': 'error',
    },
  },
  {
    files: ['**/*.svelte', '**/*.svelte.ts', '**/*.svelte.js'],
    languageOptions: {
      parserOptions: {
        parser: ts.parser,
        svelteConfig,
        extraFileExtensions: ['.svelte'],
      },
    },
  },
  {
    files: ['*.config.{js,ts,mjs,cjs}', 'svelte.config.js', 'vite.config.ts', 'src/**/*.test.ts'],
    languageOptions: {
      globals: {
        ...globals.node,
      },
    },
  },
  // All Wails RPC calls must flow through src/lib/invoke.ts.
  {
    files: ['src/**/*.{ts,js,svelte}'],
    ignores: ['src/lib/invoke.ts', 'src/**/*.test.ts'],
    rules: {
      'no-restricted-syntax': [
        'error',
        {
          selector: "MemberExpression[object.name='window'][property.name='go']",
          message: 'Use invoke() from src/lib/invoke.ts instead of accessing window.go directly.',
        },
        {
          selector: "MemberExpression[object.name='globalThis'][property.name='go']",
          message: 'Use invoke() from src/lib/invoke.ts instead of accessing globalThis.go directly.',
        },
        {
          selector: "SvelteElement[kind='html'][name.name='select']",
          message: 'Use <UiSelect> from src/components/ui instead of native <select> (DESIGN.md UI Kit rule).',
        },
      ],
    },
  },
  // Keep App.svelte free of feature module imports (allowlist only logsApi for the shell log drawer).
  {
    files: ['src/App.svelte'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              regex: '^\\./modules/(?!logs/api$)',
              message: 'App.svelte must load feature modules dynamically via moduleLoader.ts, not static imports.',
            },
          ],
        },
      ],
    },
  },
  ...moduleBoundaryConfigs,
);
