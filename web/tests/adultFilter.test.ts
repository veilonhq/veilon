import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const keys = ['adult.title', 'adult.inherit', 'adult.on', 'adult.off', 'adult.hintUser', 'adult.hintGroup', 'adult.wgNote', 'set.adultBlock', 'set.adultBlockHint', 'badge.adult', 'grp.adultShort'];

const entries = (file: string) => {
  const src = readFileSync(new URL(`../src/i18n/${file}`, import.meta.url), 'utf8');
  const out: Record<string, string> = {};
  for (const m of src.matchAll(/^\s*'([^']+)':\s*"((?:[^"\\]|\\.)*)",?$/gm)) out[m[1]] = m[2];
  return out;
};

test('adult content filter strings exist in fa and en', () => {
  const fa = entries('fa.ts');
  const en = entries('en.ts');
  for (const k of keys) {
    assert.ok(fa[k], `fa ${k}`);
    assert.ok(en[k], `en ${k}`);
  }
  assert.equal(fa['adult.inherit'], 'ارث بری');
  assert.equal(fa['adult.on'], 'روشن');
  assert.equal(fa['adult.off'], 'خاموش');
});

test('Persian adult filter strings use full spaces, never a half-space', () => {
  const fa = entries('fa.ts');
  for (const k of keys) assert.ok(!fa[k].includes('\u200c'), k);
  assert.match(fa['adult.wgNote'], /DNS/);
});
