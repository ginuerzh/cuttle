import type { CaptureRule, CaptureScope } from './api/types';

export type CaptureKind = 'route' | 'node' | 'provider';

/** The capture scope a graph id selects, or undefined for entrypoints/edges/unrouted. */
export function captureScopeOf(graphId: string): { kind: CaptureKind; id: string } | undefined {
  const kinds: CaptureKind[] = ['route', 'node', 'provider'];
  for (const kind of kinds) {
    const prefix = `${kind}:`;
    if (!graphId.startsWith(prefix)) continue;
    const id = graphId.slice(prefix.length);
    // An edge-shaped id (`node:n1|provider:p1`, `route:r1->node:n1`) names a
    // pair of entities, not one entity, so it has no single capture scope.
    if (id.includes('|') || id.includes('->')) return undefined;
    return { kind, id };
  }
  return undefined;
}

/**
 * Rules scoped to exactly this entity: one entity dimension set, equal to id,
 * and no client-model glob. A rule with a model glob is never an exact entity
 * scope, matching the backend's `Scopes()` projection.
 */
export function exactScopeRules(rules: CaptureRule[], kind: CaptureKind, id: string): CaptureRule[] {
  return rules.filter((r) => {
    if (r.clientModel) return false;
    const dims = [r.route, r.node, r.provider].filter(Boolean);
    return dims.length === 1 && r[kind] === id;
  });
}

export interface CaptureState { remaining: number; limit: number }

/** Graph-id → best (most remaining) exact-scope budget, from events scopes. */
export function capturingEntities(scopes: CaptureScope[]): Map<string, CaptureState> {
  const out = new Map<string, CaptureState>();
  for (const s of scopes) {
    const dims = [s.route, s.node, s.provider].filter(Boolean);
    if (dims.length !== 1) continue;
    const kind: CaptureKind = s.route ? 'route' : s.node ? 'node' : 'provider';
    const key = `${kind}:${dims[0]}`;
    const state = { remaining: Math.max(0, s.limit - s.used), limit: s.limit };
    const prev = out.get(key);
    if (!prev || state.remaining > prev.remaining) out.set(key, state);
  }
  return out;
}
