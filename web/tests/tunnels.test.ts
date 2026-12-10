import { test } from 'node:test';
import assert from 'node:assert/strict';
import { carries, controlOn, inboundHolder, realIPCapable, realIPWhy, tunnelHolder, TRANSPORTS, TUNNEL_PROTOCOLS, usesSNI } from '../src/lib/tunnels.ts';

test('transports and what they carry mirror the server', () => {
  assert.deepEqual(TRANSPORTS.backhaul, ['tcp', 'tcpmux', 'ws', 'wsmux', 'wss', 'wssmux', 'udp']);
  assert.equal(carries('backhaul', 'udp', 'tcp'), false);
  assert.equal(carries('backhaul', 'udp', 'udp'), true);
  assert.equal(carries('backhaul', 'wss', 'udp'), false);
  assert.equal(carries('rathole', 'noise', 'udp'), true);
  assert.equal(carries('gost', 'tls', 'udp'), true);
  assert.equal(carries('xray_reverse', 'reality', 'udp'), false);
  assert.equal(controlOn('gost', 'relay'), 'exit');
  assert.equal(controlOn('gost', 'forward'), '');
  assert.equal(controlOn('rathole'), 'entry');
});

const tun = (id: number, name: string, holds: { server: number; port: number; inbound_id?: number }[], inbounds: { id: number; remark: string; port: number; tunnel_port: number }[] = []) =>
  ({ id, name, holds, inbounds }) as never;

test('tunnel ports are locked per server', () => {
  const list = [tun(1, 'T1', [{ server: 0, port: 2333 }, { server: 0, port: 9443, inbound_id: 7 }, { server: 2, port: 41000 }], [{ id: 7, remark: 'VT', port: 2096, tunnel_port: 9443 }])];
  assert.deepEqual(tunnelHolder(list, 0, 2333), { tunnel: 'T1' });
  assert.equal(tunnelHolder(list, 1, 2333), null, 'another server is free');
  assert.equal(tunnelHolder(list, 0, 2333, 1), null, 'the tunnel being edited');
  assert.deepEqual(tunnelHolder(list, 0, 9443), { tunnel: 'T1', inbound: 'VT' });
  assert.equal(tunnelHolder(list, 0, 9443, undefined, 7), null, 'the inbound itself');
  assert.deepEqual(tunnelHolder(list, 0, 9443, 1), { tunnel: 'T1', inbound: 'VT' }, 'an inbound entry port stays locked while editing its tunnel');
});

test('inbound holders by server', () => {
  const ibs = [
    { id: 1, remark: 'M', port: 443, protocol: 'vless', serve_main: true, node_ids: [] },
    { id: 2, remark: 'N', port: 443, protocol: 'vless', serve_main: false, node_ids: [3] },
  ] as never[];
  assert.equal((inboundHolder(ibs, 0, 443) as { remark: string } | null)?.remark, 'M');
  assert.equal((inboundHolder(ibs, 3, 443) as { remark: string } | null)?.remark, 'N');
  assert.equal(inboundHolder(ibs, 4, 443), null);
  assert.equal(inboundHolder(ibs, 0, 443, 1), null);
});

test('real client IP through a tunnel mirrors tunnels.InboundRealIP', () => {
  assert.equal(realIPCapable('gost', 'forward'), false);
  assert.equal(realIPCapable('gost', 'relay'), true);
  assert.equal(realIPCapable('rathole'), true);
  const ib = { xray: true, users: true, tcp: true };
  const tun = (protocol: 'gost' | 'rathole', mode?: string, ready = true) => ({ protocol, options: { transport: 'tcp', mode }, real_ip: { capable: true, ready } });
  assert.equal(realIPWhy(tun('rathole'), ib), '');
  assert.equal(realIPWhy(tun('gost', 'forward'), ib), 'gost_forward');
  assert.equal(realIPWhy(tun('rathole'), { ...ib, xray: false }), 'engine');
  assert.equal(realIPWhy(tun('rathole'), { ...ib, users: false }), 'no_users');
  assert.equal(realIPWhy(tun('rathole'), { ...ib, tcp: false }), 'udp');
  assert.equal(realIPWhy(tun('rathole', undefined, false), ib), 'agent');
});

test('newer tunnel protocols mirror the server rules', () => {
  // spec.go: Transports, Supports, ControlOn, RealIPCapable
  assert.deepEqual(TRANSPORTS.frp, ['tcp', 'kcp', 'websocket']);
  assert.deepEqual(TRANSPORTS.udp2raw, ['faketcp', 'udp', 'icmp']);
  for (const p of ['frp', 'chisel', 'hysteria2', 'tuic', 'kcptun', 'udp2raw'] as const) {
    assert.ok(carries(p, TRANSPORTS[p][0], 'tcp') && carries(p, TRANSPORTS[p][0], 'udp'), p);
    assert.ok(realIPCapable(p), p);
  }
  assert.ok(carries('ssh', 'ssh', 'tcp') && !carries('ssh', 'ssh', 'udp'));
  assert.equal(controlOn('frp'), 'entry');
  for (const p of ['chisel', 'hysteria2', 'tuic', 'kcptun', 'udp2raw', 'ssh'] as const) assert.equal(controlOn(p), 'exit', p);
  assert.ok(usesSNI('frp', 'tcp') && usesSNI('chisel', 'tls') && !usesSNI('chisel', 'ws') && !usesSNI('ssh', 'ssh') && !usesSNI('kcptun', 'fast3'));
  assert.equal(TUNNEL_PROTOCOLS.length, 11);
});
