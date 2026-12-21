import assert from 'node:assert/strict';
import { test } from 'node:test';
import { MIERU_MUX, TT_UPSTREAMS, engineOf, inboundDefaults, isSingbox, mainOnly, nodeCapable, tlsRequired, transportsOf, withSettings } from '../src/lib/protocols.ts';

test('ShadowTLS, AnyTLS and NaiveProxy are main-only sing-box TCP protocols', () => {
  for (const p of ['shadowtls', 'anytls', 'naive'] as const) {
    assert.equal(engineOf(p), 'sing-box');
    assert.equal(isSingbox(p), true);
    assert.equal(nodeCapable(p), false);
    assert.deepEqual(transportsOf(inboundDefaults(p)), { tcp: true, udp: false });
  }
  assert.equal(tlsRequired('anytls'), true);
  assert.equal(tlsRequired('naive'), true);
  assert.equal(tlsRequired('shadowtls'), false);
});

test('defaults of the new protocols', () => {
  const st = inboundDefaults('shadowtls');
  assert.equal(st.settings.handshake_server, 'www.microsoft.com');
  assert.equal(st.settings.handshake_port, 443);
  assert.equal(st.ss_method, '2022-blake3-aes-128-gcm');
  assert.equal(st.security, 'none');
  assert.deepEqual(inboundDefaults('naive').tls?.alpn, ['h2', 'http/1.1']);
  assert.equal(inboundDefaults('anytls').security, 'tls');
  assert.equal(inboundDefaults('hysteria').settings.hop_ports, '');
});

test('settings from an older server get the new fields', () => {
  const s = withSettings({ obfs_password: 'x' } as never);
  assert.equal(s.hop_ports, '');
  assert.deepEqual(s.padding_scheme, []);
});

test('Mieru, ShadowQUIC, TrustTunnel and Hysteria v1: engines, transports, main server only', () => {
  assert.equal(engineOf('hysteria1'), 'sing-box');
  assert.equal(engineOf('mieru'), 'mihomo');
  assert.equal(engineOf('shadowquic'), 'mihomo');
  assert.equal(engineOf('trusttunnel'), 'trusttunnel');
  for (const p of ['hysteria1', 'mieru', 'shadowquic', 'trusttunnel'] as const) {
    assert.equal(nodeCapable(p), false);
    assert.equal(mainOnly(p), true);
  }
  assert.equal(mainOnly('vless'), false);
  assert.equal(mainOnly('amneziawg'), false);
  assert.deepEqual(transportsOf(inboundDefaults('mieru')), { tcp: true, udp: false });
  assert.deepEqual(transportsOf(inboundDefaults('shadowquic')), { tcp: false, udp: true });
  assert.deepEqual(transportsOf(inboundDefaults('hysteria1')), { tcp: false, udp: true });
  assert.deepEqual(transportsOf(inboundDefaults('trusttunnel')), { tcp: true, udp: true });
  const tt = inboundDefaults('trusttunnel');
  assert.deepEqual(transportsOf({ ...tt, settings: { ...tt.settings, upstream: 'http2' } }), { tcp: true, udp: false });
  assert.deepEqual(transportsOf({ ...tt, settings: { ...tt.settings, upstream: 'http3' } }), { tcp: false, udp: true });
  assert.equal(tlsRequired('hysteria1'), true);
  assert.equal(tlsRequired('trusttunnel'), true);
  assert.equal(tlsRequired('mieru'), false);
  assert.equal(tlsRequired('shadowquic'), false);
  assert.deepEqual(inboundDefaults('hysteria1').tls?.alpn, ['hysteria']);
  assert.equal(inboundDefaults('hysteria1').settings.up_mbps, 100);
  assert.equal(inboundDefaults('mieru').settings.multiplexing, 'MULTIPLEXING_LOW');
  assert.ok(MIERU_MUX.includes('MULTIPLEXING_HIGH'));
  assert.deepEqual([...TT_UPSTREAMS], ['http2', 'http3', 'both']);
  const sq = inboundDefaults('shadowquic');
  assert.equal(sq.settings.handshake_server, 'www.cloudflare.com');
  assert.equal(sq.settings.congestion, 'bbr');
});
