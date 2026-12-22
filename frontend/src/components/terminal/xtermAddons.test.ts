import assert from 'node:assert/strict';
import test from 'node:test';
import { findTerminalLinks, resolveTerminalFileDir } from './xtermLinks.ts';
import { parseOsc133Marker, parseOsc7Cwd } from './xtermOsc.ts';
import { findMatchesInLines } from './xtermSearch.ts';

test('findTerminalLinks detects https URLs, bare *.test domains, and path:line links', () => {
  const line =
    'Listening on https://shop.test/api?x=1, fallback blog.test:8080/posts and error at C:\\www\\shop\\app\\Kernel.php:42:5 and src/views/LogsView.svelte:120.';
  const links = findTerminalLinks(line);
  assert.equal(links.length, 4);
  assert.equal(links[0].kind, 'url');
  assert.equal(links[0].url, 'https://shop.test/api?x=1');
  assert.equal(links[1].kind, 'test-domain');
  assert.equal(links[1].url, 'http://blog.test:8080/posts');
  assert.equal(links[2].kind, 'file');
  assert.equal(links[2].filePath, 'C:\\www\\shop\\app\\Kernel.php');
  assert.equal(links[2].line, 42);
  assert.equal(links[2].col, 5);
  assert.equal(links[3].kind, 'file');
  assert.equal(links[3].filePath, 'src/views/LogsView.svelte');
  assert.equal(links[3].line, 120);
});

test('resolveTerminalFileDir resolves relative and absolute paths cleanly', () => {
  assert.equal(resolveTerminalFileDir('src/views/LogsView.svelte', 'C:\\www\\dev0'), 'C:\\www\\dev0\\src\\views');
  assert.equal(resolveTerminalFileDir('/var/www/app/index.php', '/var/www/app'), '/var/www/app');
  assert.equal(resolveTerminalFileDir('C:\\www\\shop\\routes.php', '.'), 'C:\\www\\shop');
});

test('findMatchesInLines finds multiple matches per line case-insensitively', () => {
  const lines = ['Error: failed to connect', 'retrying ERROR after error', 'all ok'];
  const matches = findMatchesInLines(lines, 'error');
  assert.equal(matches.length, 3);
  assert.deepEqual(matches[0], { line: 0, col: 0, length: 5 });
  assert.deepEqual(matches[1], { line: 1, col: 9, length: 5 });
  assert.deepEqual(matches[2], { line: 1, col: 21, length: 5 });
});

test('parseOsc7Cwd decodes file:// Windows and POSIX URIs', () => {
  const win = parseOsc7Cwd('file://DESKTOP-01/C:/Users/dev/my%20app/');
  assert.deepEqual(win, { path: 'C:\\Users\\dev\\my app', basename: 'my app' });

  const posix = parseOsc7Cwd('file://localhost/home/dev/project/');
  assert.deepEqual(posix, { path: '/home/dev/project', basename: 'project' });
});

test('parseOsc133Marker parses prompt, execution, and exit code markers', () => {
  assert.deepEqual(parseOsc133Marker('A'), { kind: 'prompt-start', state: 'idle', exitCode: null });
  assert.deepEqual(parseOsc133Marker('C'), { kind: 'command-exec', state: 'running', exitCode: null });
  assert.deepEqual(parseOsc133Marker('D;0'), { kind: 'command-end', state: 'ok', exitCode: 0 });
  assert.deepEqual(parseOsc133Marker('D;127'), { kind: 'command-end', state: 'err', exitCode: 127 });
});
