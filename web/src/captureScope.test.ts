import { describe, expect, it } from 'vitest';
import { captureScopeOf, capturingEntities, exactScopeRules } from './captureScope';
import type { CaptureRule, CaptureScope } from './api/types';

const rule = (over: Partial<CaptureRule>): CaptureRule => ({
  id: 'cap-1',
  reason: 'test',
  limit: 200,
  ttl: 300,
  created: '2026-12-12T00:00:00Z',
  expires: '2026-12-12T00:05:00Z',
  used: 0,
  ...over,
});

describe('captureScopeOf', () => {
  it('parses route, node and provider graph ids', () => {
    expect(captureScopeOf('route:r1')).toEqual({ kind: 'route', id: 'r1' });
    expect(captureScopeOf('node:n1')).toEqual({ kind: 'node', id: 'n1' });
    expect(captureScopeOf('provider:p1')).toEqual({ kind: 'provider', id: 'p1' });
  });

  it('has no scope for entrypoints, edges and unrouted', () => {
    expect(captureScopeOf('entrypoint:e1')).toBeUndefined();
    expect(captureScopeOf('unrouted')).toBeUndefined();
    expect(captureScopeOf('route:r1|node:n1')).toBeUndefined();
    expect(captureScopeOf('node:n1|provider:p1')).toBeUndefined();
    expect(captureScopeOf('route:r1->node:n1')).toBeUndefined();
    expect(captureScopeOf('entrypoint:e1->route:r1')).toBeUndefined();
  });
});

describe('exactScopeRules', () => {
  it('matches only the single-dimension rule for the entity', () => {
    const rules = [
      rule({ id: 'exact', node: 'n1' }),
      rule({ id: 'sibling', node: 'n2' }),
      rule({ id: 'wide', node: 'n1', provider: 'p1' }),
      rule({ id: 'route', route: 'n1' }),
    ];
    expect(exactScopeRules(rules, 'node', 'n1').map((r) => r.id)).toEqual(['exact']);
  });

  it('never matches a rule carrying a client-model glob', () => {
    const rules = [
      rule({ id: 'with-model', route: 'r1', clientModel: 'claude-*' }),
      rule({ id: 'without', route: 'r1' }),
    ];
    expect(exactScopeRules(rules, 'route', 'r1').map((r) => r.id)).toEqual(['without']);
    expect(exactScopeRules(rules, 'route', 'r1').some((r) => r.id === 'with-model')).toBe(false);
  });
});

describe('capturingEntities', () => {
  it('keys by graph id and picks the rule with the most remaining', () => {
    const scopes: CaptureScope[] = [
      { node: 'n1', used: 50, limit: 200 },
      { node: 'n1', used: 10, limit: 200 },
      { route: 'r1', used: 0, limit: 200 },
      { provider: 'p1', used: 5, limit: 100 },
    ];
    const out = capturingEntities(scopes);
    expect(out.get('node:n1')).toEqual({ remaining: 190, limit: 200 });
    expect(out.get('route:r1')).toEqual({ remaining: 200, limit: 200 });
    expect(out.get('provider:p1')).toEqual({ remaining: 95, limit: 100 });
  });

  it('skips wide rows and clamps remaining at zero', () => {
    const scopes: CaptureScope[] = [
      { route: 'r1', node: 'n1', used: 0, limit: 200 },
      { node: 'n2', used: 250, limit: 200 },
      { used: 0, limit: 200 },
    ];
    const out = capturingEntities(scopes);
    expect(out.has('route:r1')).toBe(false);
    expect(out.has('node:n1')).toBe(false);
    expect(out.get('node:n2')).toEqual({ remaining: 0, limit: 200 });
    expect(out.size).toBe(1);
  });
});
