import { test } from 'node:test';
import assert from 'node:assert/strict';
import fa from '../src/i18n/fa.ts';
import en from '../src/i18n/en.ts';
import { portCheckTone, probeUrl, ufwCommand } from '../src/lib/portCheck.ts';

// Every value the API can return in a port check has its text in both
// languages (the wizard shows t(`pc.<group>.<value>`)).
const KEYS = [
  'pc.btn', 'pc.checking', 'pc.browserTrying', 'pc.note', 'pc.unknownProc', 'pc.err',
  'pc.server.main', 'pc.server.node', 'pc.ext.title', 'pc.via.node', 'pc.via.browser', 'pc.via.browserReached', 'pc.via.browserNot',
  'pc.dns.title', 'pc.dns.arrived', 'pc.dns.recordsBad',
  ...['open', 'partial', 'local_only', 'pending', 'busy', 'blocked'].map((x) => `pc.status.${x}`),
  ...['free', 'own', 'dns_shared', 'stub', 'privileged', 'nodes_only', 'tunneled', 'inbound', 'reserved', 'tunnel', 'node_port', 'process', 'domain_taken'].map((x) => `pc.local.${x}`),
  ...['open', 'closed', 'untested', 'pending'].map((x) => `pc.ext.${x}`),
  ...['open', 'tcp_only', 'records', 'blocked', 'answer_lost', 'not_53', 'no_domain', 'unavailable', 'error'].map((x) => `pc.dns.${x}`),
  ...['ok', 'timeout', 'servfail', 'no_answer', 'error'].map((x) => `pc.res.${x}`),
  ...['free_port', 'firewall', 'ufw', 'browser_network', 'udp_unverified', 'no_prober', 'own_port', 'privileged', 'dns_domain', 'dns_records', 'dns_port', 'dns_stub', 'dns_stub_ok', 'nodes_only', 'tunneled'].map((x) => `pc.hint.${x}`),
];

test('port check texts exist in fa and en', () => {
  for (const [lang, d] of [['fa', fa], ['en', en]] as const) {
    const missing = KEYS.filter((k) => !((d as Record<string, string>)[k] ?? '').trim());
    assert.deepEqual(missing, [], `${lang}: missing port check texts`);
  }
  assert.equal((fa as Record<string, string>)['pc.btn'], 'بررسی پورت');
  assert.equal((en as Record<string, string>)['pc.btn'], 'Check port');
});

test('Persian port check texts use full spaces, not ZWNJ', () => {
  for (const [k, v] of Object.entries(fa as Record<string, string>)) {
    if (k.startsWith('pc.')) assert.ok(!v.includes('\u200c'), `${k} has a ZWNJ`);
  }
});

test('port check texts do not name other panels', () => {
  for (const d of [fa, en] as Record<string, string>[]) {
    for (const [k, v] of Object.entries(d)) {
      if (k.startsWith('pc.')) assert.ok(!/x-?ui|marzban|hiddify|sanaei|remnawave/i.test(v), `${k}: ${v}`);
    }
  }
});

test('tone, probe URL and ufw command', () => {
  assert.equal(portCheckTone('open'), 'good');
  assert.equal(portCheckTone('busy'), 'bad');
  assert.equal(portCheckTone('blocked'), 'bad');
  assert.equal(portCheckTone('local_only'), 'warn');
  assert.equal(portCheckTone('partial'), 'warn');
  // An HTTPS panel must probe over HTTPS (mixed content is blocked).
  assert.equal(probeUrl({ protocol: 'https:', hostname: '13.49.190.211' }, { port: 2096, path: '/veilon-port-check/ab' }), 'https://13.49.190.211:2096/veilon-port-check/ab');
  assert.equal(probeUrl({ protocol: 'http:', hostname: 'panel.example.com' }, { port: 80, path: '/x' }), 'http://panel.example.com:80/x');
  assert.equal(ufwCommand(443, true, false), 'sudo ufw allow 443/tcp');
  assert.equal(ufwCommand(8443, false, true), 'sudo ufw allow 8443/udp');
  assert.equal(ufwCommand(53, true, true), 'sudo ufw allow 53');
});
