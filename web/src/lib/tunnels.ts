// Tunnel rules mirrored from the server (panel/internal/tunnel/spec.go):
// which transports each protocol has, what each carries, and where the
// tunnel port lives. Port checks mirror panel/internal/tunnels (a tunnel's
// ports are locked per server against inbounds and other tunnels).
import type { Inbound, RealIPWhy, Tunnel, TunnelProtocol } from '@/api/types';

export const TUNNEL_PROTOCOLS: TunnelProtocol[] = ['backhaul', 'rathole', 'gost', 'xray_reverse', 'frp', 'chisel', 'hysteria2', 'tuic', 'kcptun', 'udp2raw', 'ssh'];

export const TRANSPORTS: Record<TunnelProtocol, string[]> = {
  backhaul: ['tcp', 'tcpmux', 'ws', 'wsmux', 'wss', 'wssmux', 'udp'],
  rathole: ['noise', 'tcp'],
  gost: ['tls', 'mtls', 'wss', 'tcp'],
  xray_reverse: ['reality', 'tls', 'none'],
  frp: ['tcp', 'kcp', 'websocket'],
  chisel: ['tls', 'ws'],
  hysteria2: ['quic', 'salamander'],
  tuic: ['quic'],
  kcptun: ['fast3', 'fast2', 'fast', 'normal'],
  udp2raw: ['faketcp', 'udp', 'icmp'],
  ssh: ['ssh'],
};

/** Protocols that use a TLS certificate whose SNI the admin may set. */
export function usesSNI(p: TunnelProtocol, transport: string, mode?: string): boolean {
  switch (p) {
    case 'xray_reverse':
    case 'frp':
    case 'hysteria2':
    case 'tuic':
      return true;
    case 'gost':
      return mode === 'relay' && transport !== 'tcp';
    case 'backhaul':
      return transport.startsWith('wss');
    case 'chisel':
      return transport === 'tls';
    default:
      return false;
  }
}

/** Whether the protocol over this transport carries tcp or udp. */
export function carries(p: TunnelProtocol, transport: string, l4: 'tcp' | 'udp'): boolean {
  switch (p) {
    case 'backhaul':
      return transport === 'udp' ? l4 === 'udp' : l4 === 'tcp';
    case 'rathole':
    case 'gost':
    case 'frp':
    case 'chisel':
    case 'hysteria2':
    case 'tuic':
    case 'kcptun':
    case 'udp2raw':
      return true;
    case 'xray_reverse':
    case 'ssh':
      return l4 === 'tcp';
  }
}

/** Which server listens on the tunnel port ('' = none: GOST forward). */
export function controlOn(p: TunnelProtocol, mode?: string): 'entry' | 'exit' | '' {
  if (p === 'gost') return mode === 'forward' ? '' : 'exit';
  if (p === 'backhaul' || p === 'rathole' || p === 'xray_reverse' || p === 'frp') return 'entry';
  return 'exit';
}

/** The tunnel holding `port` on `server` (0 = main), apart from tunnel
 * `selfTunnel` and the entry port of inbound `selfInbound`. */
export function tunnelHolder(tunnels: Tunnel[], server: number, port: number, selfTunnel?: number, selfInbound?: number): { tunnel: string; inbound?: string } | null {
  for (const t of tunnels) {
    for (const h of t.holds) {
      if (h.server !== server || h.port !== port) continue;
      if (h.inbound_id && h.inbound_id === selfInbound) continue;
      if (t.id === selfTunnel && !h.inbound_id) continue;
      if (h.inbound_id) {
        const ib = t.inbounds.find((x) => x.id === h.inbound_id);
        return { tunnel: t.name, inbound: ib?.remark ?? '' };
      }
      return { tunnel: t.name };
    }
  }
  return null;
}

/** Servers an inbound runs on, as ids (0 = main). */
export function inboundServers(ib: Pick<Inbound, 'serve_main' | 'node_ids'>): number[] {
  const nodes = ib.node_ids ?? [];
  return [...(ib.serve_main || nodes.length === 0 ? [0] : []), ...nodes];
}

/** The inbound on `server` using `port`, apart from `selfInbound`. */
export function inboundHolder(inbounds: Inbound[], server: number, port: number, selfInbound?: number): Inbound | null {
  return inbounds.find((ib) => ib.id !== selfInbound && ib.protocol !== 'tun' && ib.port === port && inboundServers(ib).includes(server)) ?? null;
}

/** Whether a tunnel of this protocol (and GOST mode) can pass the clients'
 * real IP (mirrors tunnel.RealIPCapable): GOST forward reaches the inbound
 * on the exit's public port, where a PROXY header could be forged. */
export function realIPCapable(p: TunnelProtocol, mode?: string): boolean {
  return p !== 'gost' || mode !== 'forward';
}

/** What realIPWhy needs to know about the inbound (from lib/protocols:
 * engineOf, hasUsers, transportsOf), passed in so this file has no runtime
 * imports. */
export interface RealIPInbound {
  xray: boolean;
  users: boolean;
  tcp: boolean;
}

/** Why an inbound served through tunnel `t` would not see its clients' real
 * IP ('' = it does), mirroring tunnels.InboundRealIP. */
export function realIPWhy(t: Pick<Tunnel, 'protocol' | 'options' | 'real_ip'>, ib: RealIPInbound): RealIPWhy {
  if (!realIPCapable(t.protocol, t.options.mode)) return 'gost_forward';
  if (!ib.xray) return 'engine';
  if (!ib.users) return 'no_users';
  if (!ib.tcp) return 'udp';
  if (t.real_ip && !t.real_ip.ready) return 'agent';
  return '';
}
