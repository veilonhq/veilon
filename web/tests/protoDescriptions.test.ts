import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ALL_PROTOCOLS } from '../src/lib/protocols.ts';
import fa from '../src/i18n/fa.ts';
import en from '../src/i18n/en.ts';

// Every protocol card in the inbound wizard shows t(`inb.proto.<id>`); a
// missing key shows the raw key to the admin.
test('every protocol has an inb.proto description in fa and en', () => {
  const dicts: [string, Record<string, string>][] = [['fa', fa as Record<string, string>], ['en', en as Record<string, string>]];
  for (const [lang, d] of dicts) {
    const missing = ALL_PROTOCOLS.filter((p) => !(typeof d[`inb.proto.${p}`] === 'string' && d[`inb.proto.${p}`].trim()));
    assert.deepEqual(missing, [], `${lang}: protocols without inb.proto.* text`);
  }
});

test('Persian protocol descriptions use full spaces, not ZWNJ', () => {
  for (const p of ALL_PROTOCOLS) {
    const v = (fa as Record<string, string>)[`inb.proto.${p}`] ?? '';
    assert.ok(!v.includes('\u200c'), `inb.proto.${p} has a ZWNJ`);
  }
});
