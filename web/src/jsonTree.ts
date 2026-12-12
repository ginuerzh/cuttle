import type { DataNode } from 'antd/es/tree';

export const STRING_PREVIEW_LENGTH = 80;

/** Escapes path metacharacters in an object key so node keys stay unambiguous. */
function escapeKey(key: string): string {
  return key.replace(/\\/g, '\\\\').replace(/\./g, '\\.').replace(/\[/g, '\\[').replace(/\]/g, '\\]');
}

export function lookupPathValue(value: unknown, path: string): unknown {
  let rest = path === 'root' ? '$' : path;
  if (!rest.startsWith('$')) return undefined;
  rest = rest.slice(1);
  let current: unknown = value;
  let i = 0;
  while (i < rest.length) {
    if (rest[i] === '.') {
      i += 1;
      let key = '';
      while (i < rest.length && rest[i] !== '.' && rest[i] !== '[') {
        if (rest[i] === '\\' && i + 1 < rest.length) {
          key += rest[i + 1];
          i += 2;
        } else {
          key += rest[i];
          i += 1;
        }
      }
      if (current === null || typeof current !== 'object' || Array.isArray(current)) return undefined;
      current = (current as Record<string, unknown>)[key];
    } else if (rest[i] === '[') {
      const end = rest.indexOf(']', i);
      if (end === -1) return undefined;
      const raw = rest.slice(i + 1, end);
      if (!/^\d+$/.test(raw)) return undefined;
      if (!Array.isArray(current)) return undefined;
      current = current[Number(raw)];
      i = end + 1;
    } else {
      return undefined;
    }
    if (current === undefined) return undefined;
  }
  return current;
}

/**
 * Parses a captured-body preview into a value. Returns `undefined` only when
 * the text does not parse; a parsed JSON `null` is a valid value.
 *
 * For SSE previews the stored text is a single event with framing: only the
 * `data:` lines are joined (with `\n`) and parsed, `event:`/`id:`/`retry:`
 * lines are ignored, and a bare `[DONE]` payload comes back as the string
 * `'[DONE]'`.
 */
export function parsePreview(text: string, isSSE: boolean): unknown | undefined {
  if (!isSSE) {
    try {
      return JSON.parse(text);
    } catch {
      return undefined;
    }
  }
  const dataLines: string[] = [];
  for (const rawLine of text.split('\n')) {
    const line = rawLine.endsWith('\r') ? rawLine.slice(0, -1) : rawLine;
    if (!line.startsWith('data:')) {
      continue;
    }
    let payload = line.slice('data:'.length);
    if (payload.startsWith(' ')) {
      payload = payload.slice(1);
    }
    dataLines.push(payload);
  }
  if (dataLines.length === 0) {
    return undefined;
  }
  const joined = dataLines.join('\n');
  if (joined.trim() === '[DONE]') {
    return '[DONE]';
  }
  try {
    return JSON.parse(joined);
  } catch {
    return undefined;
  }
}

function escapePreview(value: string): string {
  return value
    .replace(/\\/g, '\\\\')
    .replace(/"/g, '\\"')
    .replace(/\n/g, '\\n');
}

function nodeFor(name: string, path: string, value: unknown): DataNode {
  if (value === null) {
    return { key: path, title: `${name}: null (null)` };
  }
  if (Array.isArray(value)) {
    if (value.length === 0) {
      return { key: path, title: `${name}: [] (0)` };
    }
    return {
      key: path,
      title: `${name}: [${value.length}]`,
      children: value.map((item, index) =>
        nodeFor(`[${index}]`, `${path}[${index}]`, item),
      ),
    };
  }
  if (typeof value === 'object') {
    const entries = Object.entries(value);
    if (entries.length === 0) {
      return { key: path, title: `${name}: {} (0)` };
    }
    return {
      key: path,
      title: `${name}: {${entries.length}}`,
      children: entries.map(([key, item]) => nodeFor(key, `${path}.${escapeKey(key)}`, item)),
    };
  }
  if (typeof value === 'string') {
    const preview = escapePreview(value.slice(0, STRING_PREVIEW_LENGTH));
    const ellipsis = value.length > STRING_PREVIEW_LENGTH ? '…' : '';
    return { key: path, title: `${name}: "${preview}${ellipsis}" (string)` };
  }
  return { key: path, title: `${name}: ${String(value)} (${typeof value})` };
}

/**
 * Maps a parsed preview value to antd `Tree` data. A non-empty container is
 * wrapped in a synthetic root keyed `root` titled `$`; a scalar, null or
 * empty-container root is a single leaf node keyed `root`. Child keys are
 * full paths (`$.a[0].b`); object keys escape `.`, `[`, `]` and `\`, so
 * `{"a.b":1}` and `{"a":{"b":1}}` stay distinct. Use `lookupPathValue` to
 * recover a node's value from its key.
 */
export function toTreeData(value: unknown): DataNode[] {
  if (Array.isArray(value) && value.length > 0) {
    return [
      {
        key: 'root',
        title: '$',
        children: value.map((item, index) =>
          nodeFor(`[${index}]`, `$[${index}]`, item),
        ),
      },
    ];
  }
  if (value !== null && typeof value === 'object' && !Array.isArray(value)) {
    const entries = Object.entries(value);
    if (entries.length > 0) {
      return [
        {
          key: 'root',
          title: '$',
          children: entries.map(([key, item]) => nodeFor(key, `$.${escapeKey(key)}`, item)),
        },
      ];
    }
  }
  return [{ ...nodeFor('$', '$', value), key: 'root' }];
}

/**
 * Keys expanded on mount: the root plus every depth-1 child, so the first
 * two layers are open.
 */
export function initialExpandedKeys(value: unknown): string[] {
  const keys = ['root'];
  if (Array.isArray(value)) {
    value.forEach((_, index) => keys.push(`$[${index}]`));
  } else if (value !== null && typeof value === 'object') {
    for (const key of Object.keys(value)) {
      keys.push(`$.${escapeKey(key)}`);
    }
  }
  return keys;
}
