import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ALL_PROTOCOLS, DNS_RESOLVERS, inDomain, inboundDefaults, isDnsTunnel, mainOnly, portHint, suggestNsHost, transportsOf } from '../src/lib/protocols.ts';

test('no protocol pre-fills the port of a new inbound', () => {
  assert.equal(ALL_PROTOCOLS.length, 26);
  for (const p of ALL_PROTOCOLS) {
    assert.equal(inboundDefaults(p).port, 0, `${p} must start with an empty port`);
  }
});

test('port hints are placeholders only', () => {
  assert.equal(portHint('vless'), '443');
  assert.equal(portHint('tun'), '');
  for (const p of ALL_PROTOCOLS) assert.equal(typeof portHint(p), 'string');
});

test('socks: password auth and UDP by default, SOCKS port hint', () => {
  const d = inboundDefaults('socks');
  assert.equal(d.settings.udp, true);
  assert.equal(!!d.settings.no_auth, false);
  assert.equal(d.security, 'none');
  assert.equal(portHint('socks'), '1080');
});

test('DNS tunnels: port 53 hint, defaults, main server only, TCP and UDP', () => {
  for (const p of ['dnstt', 'noizdns', 'slipstream', 'vaydns'] as const) {
    assert.ok(isDnsTunnel(p), p);
    assert.ok(mainOnly(p), p);
    assert.equal(portHint(p), '53');
    const d = inboundDefaults(p);
    assert.equal(d.port, 0);
    assert.deepEqual(d.settings.resolvers, DNS_RESOLVERS);
    assert.deepEqual(transportsOf(d), { tcp: true, udp: true });
  }
  assert.equal(inboundDefaults('dnstt').settings.mtu, 1232);
  assert.equal(inboundDefaults('vaydns').settings.record_type, 'txt');
  assert.ok(!isDnsTunnel('vless'));
});

test('DNS tunnels: NS host suggestion and domain nesting', () => {
  assert.equal(suggestNsHost('t.example.com'), 'ns.example.com');
  assert.equal(suggestNsHost('T.Example.COM.'), 'ns.example.com');
  assert.equal(suggestNsHost('a.b.example.co.uk'), 'ns.b.example.co.uk');
  assert.equal(suggestNsHost('example.com'), '');
  assert.equal(suggestNsHost('localhost'), '');
  assert.ok(inDomain('t.example.com', 't.example.com'));
  assert.ok(inDomain('x.t.example.com', 't.example.com'));
  assert.ok(!inDomain('ns.example.com', 't.example.com'));
  assert.ok(!inDomain('xt.example.com', 't.example.com'));
});

test('a new DNS tunnel gets a short free subdomain next to the others (same as inbounds.SuggestDNSDomain)', async () => {
  const { suggestDnsDomain } = await import('../src/lib/protocols.ts');
  assert.equal(suggestDnsDomain('example.com', [], 'ns.example.com'), 't.example.com');
  assert.equal(suggestDnsDomain('example.com', ['t.example.com'], 'ns.example.com'), 'n.example.com');
  assert.equal(suggestDnsDomain('example.com', ['t.example.com', 'n.example.com', 's.example.com'], 'ns.example.com'), 'v.example.com');
  assert.equal(suggestDnsDomain('example.com', ['x.t.example.com'], 'ns.example.com'), 'n.example.com');
  assert.equal(suggestDnsDomain('example.com', [], 't.example.com'), 'n.example.com');
  assert.equal(suggestDnsDomain('', [], ''), '');
});
