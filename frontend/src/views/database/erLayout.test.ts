import assert from 'node:assert/strict';
import test from 'node:test';
import {
  HEADER_H,
  MAX_SCALE,
  MIN_SCALE,
  ROW_H,
  clampScale,
  computeERLayout,
  crowFootPath,
  oneTickPath,
} from './erLayout.ts';

test('computeERLayout returns empty graph for null or empty diagrams', () => {
  assert.deepEqual(computeERLayout(null), { nodes: [], edges: [], width: 0, height: 0 });
  assert.deepEqual(computeERLayout({ tables: [], edges: [] } as never), {
    nodes: [],
    edges: [],
    width: 0,
    height: 0,
  });
});

test('computeERLayout floats referenced parent tables before child tables', () => {
  const diagram = {
    tables: [
      {
        name: 'orders',
        columns: [
          { name: 'id', type: 'bigint', primaryKey: true },
          { name: 'user_id', type: 'bigint', primaryKey: false },
        ],
      },
      {
        name: 'users',
        columns: [
          { name: 'id', type: 'bigint', primaryKey: true },
          { name: 'email', type: 'varchar(255)', primaryKey: false },
        ],
      },
    ],
    edges: [{ fromTable: 'orders', fromColumn: 'user_id', toTable: 'users', toColumn: 'id' }],
  };
  const layout = computeERLayout(diagram as never);
  assert.equal(layout.nodes.length, 2);
  assert.equal(layout.nodes[0].table.name, 'users');
  assert.equal(layout.nodes[1].table.name, 'orders');
  assert.ok(layout.nodes[1].fkCols.has('user_id'));
  assert.equal(layout.nodes[0].h, HEADER_H + 2 * ROW_H + 6);
  assert.equal(layout.edges.length, 1);
  assert.equal(layout.edges[0].selfRef, false);
  assert.ok(layout.edges[0].path.startsWith('M '));
  assert.ok(layout.width > 400 && layout.height > 100);
});

test('computeERLayout handles self-referencing and cyclic foreign keys safely', () => {
  const diagram = {
    tables: [
      {
        name: 'categories',
        columns: [
          { name: 'id', type: 'int', primaryKey: true },
          { name: 'parent_id', type: 'int' },
        ],
      },
      {
        name: 'a',
        columns: [
          { name: 'id', type: 'int', primaryKey: true },
          { name: 'b_id', type: 'int' },
        ],
      },
      {
        name: 'b',
        columns: [
          { name: 'id', type: 'int', primaryKey: true },
          { name: 'a_id', type: 'int' },
        ],
      },
    ],
    edges: [
      { fromTable: 'categories', fromColumn: 'parent_id', toTable: 'categories', toColumn: 'id' },
      { fromTable: 'a', fromColumn: 'b_id', toTable: 'b', toColumn: 'id' },
      { fromTable: 'b', fromColumn: 'a_id', toTable: 'a', toColumn: 'id' },
      { fromTable: 'missing', fromColumn: 'x', toTable: 'a', toColumn: 'id' },
    ],
  };
  const layout = computeERLayout(diagram as never);
  assert.equal(layout.nodes.length, 3);
  assert.equal(layout.edges.length, 3);
  const selfEdge = layout.edges.find((e) => e.selfRef);
  assert.ok(selfEdge);
  assert.equal(selfEdge.dir1, 1);
  assert.equal(selfEdge.dir2, 1);
});

test('computeERLayout routes edges cleanly across multiple rows', () => {
  const tables = Array.from({ length: 6 }, (_, i) => ({
    name: `t${i}`,
    columns: [{ name: 'id', type: 'int', primaryKey: true }],
  }));
  const edges = [{ fromTable: 't0', fromColumn: 'id', toTable: 't3', toColumn: 'id' }];
  const layout = computeERLayout({ tables, edges } as never);
  assert.equal(layout.nodes.length, 6);
  assert.equal(layout.edges.length, 1);
  assert.ok(layout.edges[0].path.includes(' C '));
});

test('clampScale, crowFootPath, and oneTickPath honor bounds and directions', () => {
  assert.equal(clampScale(0.01), MIN_SCALE);
  assert.equal(clampScale(99), MAX_SCALE);
  assert.equal(clampScale(1.25), 1.25);

  assert.equal(crowFootPath(100, 50, 1), 'M 109 45.5 L 100 50 L 109 54.5');
  assert.equal(crowFootPath(100, 50, -1), 'M 91 45.5 L 100 50 L 91 54.5');
  assert.equal(oneTickPath(100, 50, 1), 'M 107 45.5 L 107 54.5');
  assert.equal(oneTickPath(100, 50, -1), 'M 93 45.5 L 93 54.5');
});

test('computeERLayout enforces minimum width and height for columnless table', () => {
  const layout = computeERLayout({ tables: [{ name: 't', columns: [] }], edges: [] } as never);
  assert.equal(layout.nodes.length, 1);
  assert.equal(layout.nodes[0].w, 210);
  assert.equal(layout.nodes[0].h, HEADER_H + ROW_H + 6);
});

test('computeERLayout caps node width at 290 for very long column names', () => {
  const layout = computeERLayout({
    tables: [{ name: 'x'.repeat(80), columns: [{ name: 'very_long_col'.repeat(5), type: 'character varying(255)' }] }],
    edges: [],
  } as never);
  assert.equal(layout.nodes[0].w, 290);
});

test('computeERLayout falls back to table header Y when edge column is absent', () => {
  const layout = computeERLayout({
    tables: [
      { name: 'a', columns: [{ name: 'id', type: 'int' }] },
      { name: 'b', columns: [{ name: 'id', type: 'int' }] },
    ],
    edges: [{ fromTable: 'a', fromColumn: 'missing_fk', toTable: 'b', toColumn: 'missing_pk' }],
  } as never);
  assert.equal(layout.edges.length, 1);
  assert.equal(layout.edges[0].y1, layout.nodes[0].y + HEADER_H / 2);
});
