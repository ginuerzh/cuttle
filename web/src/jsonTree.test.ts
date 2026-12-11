import { describe, expect, it } from 'vitest';
import { initialExpandedKeys, lookupPathValue, parsePreview, toTreeData } from './jsonTree';
import type { DataNode } from 'antd/es/tree';

const leaves = (nodes: DataNode[]): DataNode[] =>
  nodes.flatMap((n) => (n.children ? leaves(n.children) : [n]));

// Branch titles are asserted below, and `leaves` recurses past branch nodes,
// so that test needs a traversal that also yields the branches.
const allNodes = (nodes: DataNode[]): DataNode[] =>
  nodes.flatMap((n) => [n, ...(n.children ? allNodes(n.children) : [])]);

describe('parsePreview', () => {
  it('parses plain JSON objects, arrays and scalars', () => {
    expect(parsePreview('{"a":1}', false)).toEqual({ a: 1 });
    expect(parsePreview('[true,null]', false)).toEqual([true, null]);
    expect(parsePreview('"hi"', false)).toBe('hi');
  });

  it('returns undefined for malformed or clipped text', () => {
    expect(parsePreview('{"a":', false)).toBeUndefined();
    expect(parsePreview('not json', false)).toBeUndefined();
  });

  it('treats JSON null as a value, not a failure', () => {
    expect(parsePreview('null', false)).toBeNull();
  });

  it('strips SSE framing and joins multi-line data', () => {
    const sse = 'event: message\ndata: {"choices":\ndata: [{"delta":{"content":"x"}}]}\n\n';
    expect(parsePreview(sse, true)).toEqual({ choices: [{ delta: { content: 'x' } }] });
  });

  it('returns the DONE sentinel as a string scalar', () => {
    expect(parsePreview('data: [DONE]\n\n', true)).toBe('[DONE]');
  });

  it('returns undefined when an SSE event carries no data lines', () => {
    expect(parsePreview('event: ping\n\n', true)).toBeUndefined();
  });
});

describe('toTreeData', () => {
  it('titles the root and counts object children', () => {
    const [root] = toTreeData({ a: 1, b: 2 });
    expect(root.key).toBe('root');
    expect(root.title).toBe('$');
    expect(root.children).toHaveLength(2);
  });

  it('titles arrays with their length and objects with their child count', () => {
    const titles = allNodes(toTreeData({ list: [1, 2, 3], obj: { x: 1 } })).map((n) => n.title);
    expect(titles).toContain('list: [3]');
    expect(titles).toContain('obj: {1}');
  });

  it('suffixes scalars with their type', () => {
    const titles = leaves(toTreeData({ s: 'v', n: 42, b: true, z: null })).map((n) => n.title);
    expect(titles).toContain('s: "v" (string)');
    expect(titles).toContain('n: 42 (number)');
    expect(titles).toContain('b: true (boolean)');
    expect(titles).toContain('z: null (null)');
  });

  it('previews long strings at 80 chars with an ellipsis', () => {
    const long = 'x'.repeat(120);
    const [leaf] = leaves(toTreeData({ s: long }));
    expect(String(leaf.title)).toContain(`${'x'.repeat(80)}…`);
    expect(String(leaf.title)).not.toContain('x'.repeat(81));
  });

  it('renders empty containers as unexpandable leaves', () => {
    const nodes = leaves(toTreeData({ o: {}, a: [] }));
    expect(nodes.map((n) => n.title)).toEqual(['o: {} (0)', 'a: [] (0)']);
    expect(nodes.every((n) => !n.children)).toBe(true);
  });

  it('keys nested nodes by full path', () => {
    const [root] = toTreeData({ a: [{ b: 1 }] });
    const item = root.children?.[0].children?.[0] as DataNode;
    expect(item.key).toBe('$.a[0]');
    expect(item.children?.[0].key).toBe('$.a[0].b');
  });

  it('escapes dotted object keys so flat and nested paths stay distinct', () => {
    const [root] = toTreeData({ 'a.b': 1, a: { b: 2 } });
    const flat = root.children?.[0] as DataNode;
    const nested = root.children?.[1].children?.[0] as DataNode;
    expect(flat.key).toBe('$.a\\.b');
    expect(nested.key).toBe('$.a.b');
  });
});

describe('lookupPathValue', () => {
  it('recovers values by path, root included', () => {
    const value = { a: [{ b: 1 }] };
    expect(lookupPathValue(value, '$')).toBe(value);
    expect(lookupPathValue(value, 'root')).toBe(value);
    expect(lookupPathValue(value, '$.a')).toEqual([{ b: 1 }]);
    expect(lookupPathValue(value, '$.a[0].b')).toBe(1);
  });

  it('treats an escaped dot or bracket as part of the key', () => {
    expect(lookupPathValue({ 'a.b': 1, a: { b: 2 } }, '$.a\\.b')).toBe(1);
    expect(lookupPathValue({ 'a.b': 1, a: { b: 2 } }, '$.a.b')).toBe(2);
    expect(lookupPathValue({ 'x[0]': 3 }, '$.x\\[0\\]')).toBe(3);
  });

  it('returns undefined for missing paths', () => {
    expect(lookupPathValue({ a: 1 }, '$.a.b')).toBeUndefined();
    expect(lookupPathValue({ a: 1 }, '$.nope')).toBeUndefined();
  });
});

describe('initialExpandedKeys', () => {
  it('expands only the root and its children (depth down to 2)', () => {
    const keys = initialExpandedKeys({ a: { b: { c: 1 } }, list: [{ x: 1 }] });
    expect(keys).toContain('root');
    expect(keys).toContain('$.a');
    expect(keys).toContain('$.list');
    expect(keys).not.toContain('$.a.b');
    expect(keys).not.toContain('$.list[0]');
  });

  it('escapes dotted depth-1 keys the same way toTreeData does', () => {
    const keys = initialExpandedKeys({ 'a.b': 1 });
    expect(keys).toContain('$.a\\.b');
    expect(keys).not.toContain('$.a.b');
  });

  it('expands a scalar root alone', () => {
    expect(initialExpandedKeys('hi')).toEqual(['root']);
    expect(initialExpandedKeys({})).toEqual(['root']);
  });
});
