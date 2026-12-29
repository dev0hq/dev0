import assert from 'node:assert/strict';
import test from 'node:test';
import { panelButtonVariant, panelToneClass, validatePluginPanelSchema } from './pluginTabSchema.ts';

test('validatePluginPanelSchema rejects non-objects and blank titles', () => {
  assert.equal(validatePluginPanelSchema(null), null);
  assert.equal(validatePluginPanelSchema('str'), null);
  assert.equal(validatePluginPanelSchema({ title: '   ' }), null);
});

test('validatePluginPanelSchema parses valid cards, tables, and actions', () => {
  const schema = validatePluginPanelSchema({
    title: 'Queue Inspector',
    cards: [
      { id: 'c1', label: 'Jobs', value: '12', tone: 'ok', hint: 'active' },
      { id: 'c2', label: 'Bad', value: '1', tone: 'invalid-tone' },
      { id: 'c3' }, // dropped: missing label/value
    ],
    tables: [
      { id: 't1', title: 'Recent', columns: ['id', 42, 'name'], rows: [['1', 99], 'skip'] },
      { id: 't2' }, // dropped
    ],
    actions: [
      { id: 'a1', label: 'Retry', method: 'queue.retry', tone: 'primary' },
      { id: 'a2', label: 'Purge', method: 'queue.purge', tone: 'unknown' },
      { id: 'a3' }, // dropped
    ],
  });
  assert.ok(schema);
  assert.equal(schema.cards?.length, 2);
  assert.equal(schema.cards?.[0]?.tone, 'ok');
  assert.equal(schema.cards?.[1]?.tone, '');
  assert.equal(schema.tables?.length, 1);
  assert.deepEqual(schema.tables?.[0]?.columns, ['id', 'name']);
  assert.deepEqual(schema.tables?.[0]?.rows, [['1', '99']]);
  assert.equal(schema.actions?.length, 2);
  assert.equal(schema.actions?.[1]?.tone, '');
});

test('validatePluginPanelSchema defaults missing arrays safely', () => {
  const schema = validatePluginPanelSchema({ title: 'Empty' });
  assert.deepEqual(schema, { title: 'Empty', cards: [], tables: [], actions: [] });
});

test('panelToneClass allows only known tones', () => {
  assert.equal(panelToneClass('ok'), 'ok');
  assert.equal(panelToneClass('warn'), 'warn');
  assert.equal(panelToneClass('err'), 'err');
  assert.equal(panelToneClass('muted'), 'muted');
  assert.equal(panelToneClass('custom'), '');
  assert.equal(panelToneClass(undefined), '');
});

test('panelButtonVariant maps only primary and danger', () => {
  assert.equal(panelButtonVariant('primary'), 'primary');
  assert.equal(panelButtonVariant('danger'), 'danger');
  assert.equal(panelButtonVariant('warn'), 'default');
  assert.equal(panelButtonVariant(undefined), 'default');
});

test('validatePluginPanelSchema stringifies null table cells to empty string', () => {
  const schema = validatePluginPanelSchema({
    title: 'Nulls',
    tables: [{ id: 't', columns: ['a'], rows: [[null, undefined, false]] }],
  });
  assert.deepEqual(schema?.tables?.[0]?.rows, [['', '', 'false']]);
});
