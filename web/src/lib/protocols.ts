import type { EngineName, InboundInput, InboundSettings, Network, Protocol, Security, VlessEnc } from '@/api/types';

/** Protocol groups shown in the inbound wizard (order matters). */
export const PROTOCOL_GROUPS: { id: 'proxy' | 'stealth' | 'quic' | 'vpn' | 'dns' | 'utility'; protocols: Protocol[] }[] = [
  { id: 'proxy', protocols: ['vless', 'vmess', 'trojan', 'shadowsocks'] },
  { id: 'stealth', protocols: ['shadowtls', 'anytls', 'naive', 'trusttunnel', 'mieru'] },
  { id: 'quic', protocols: ['hysteria', 'tuic', 'masque', 'shadowquic', 'hysteria1'] },
  { id: 'vpn', protocols: ['wireguard', 'amneziawg', 'tun'] },
  { id: 'dns', protocols: ['dnstt', 'noizdns', 'slipstream', 'vaydns'] },
  { id: 'utility', protocols: ['http', 'mixed', 'socks', 'tunnel', 'mtproto'] },
];

export const ALL_PROTOCOLS: Protocol[] = PROTOCOL_GROUPS.flatMap((g) => g.protocols);

export const PROTO_NAME: Record<Protocol, string> = {
  vless: 'VLESS',
  vmess: 'VMess',
  trojan: 'Trojan',
  shadowsocks: 'Shadowsocks',
  hysteria: 'Hysteria2',
  tuic: 'TUIC',
  masque: 'MASQUE',
  wireguard: 'WireGuard',
  amneziawg: 'AmneziaWG',
  tun: 'TUN',
  http: 'HTTP',
  mixed: 'Mixed',
  socks: 'SOCKS',
  tunnel: 'Tunnel',
  mtproto: 'MTProto',
  shadowtls: 'ShadowTLS',
  anytls: 'AnyTLS',
  naive: 'NaiveProxy',
  hysteria1: 'Hysteria v1',
  mieru: 'Mieru',
  shadowquic: 'ShadowQUIC',
  trusttunnel: 'TrustTunnel',
  dnstt: 'dnstt',
  noizdns: 'NoizDNS',
  slipstream: 'Slipstream',
  vaydns: 'VayDNS',
};

export const protoName = (p: string) => PROTO_NAME[p as Protocol] ?? p;

/** Short protocol tag for compact cards. */
const PROTO_SHORT: Partial<Record<Protocol, string>> = { shadowsocks: 'SS', hysteria: 'HY2', wireguard: 'WG', amneziawg: 'AWG', mtproto: 'MTP', shadowtls: 'STLS', anytls: 'ANY', naive: 'NAIVE', hysteria1: 'HY1', shadowquic: 'SQ', trusttunnel: 'TT', dnstt: 'DNSTT', noizdns: 'NOIZ', slipstream: 'SLIP', vaydns: 'VAY' };
export const protoShort = (p: string) => PROTO_SHORT[p as Protocol] ?? p.toUpperCase();

/** The process that serves a protocol; mirrors inbounds.Engine on the server. */
export function engineOf(p: Protocol): EngineName {
  if (p === 'tuic' || p === 'shadowtls' || p === 'anytls' || p === 'naive' || p === 'hysteria1') return 'sing-box';
  if (p === 'mieru' || p === 'shadowquic') return 'mihomo';
  if (p === 'trusttunnel') return 'trusttunnel';
  if (p === 'dnstt' || p === 'noizdns') return 'dnstt';
  if (p === 'slipstream') return 'slipstream';
  if (p === 'vaydns') return 'vaydns';
  if (p === 'mtproto') return 'mtg';
  if (p === 'amneziawg') return 'amneziawg';
  return 'xray';
}

export const ENGINE_NAME: Record<string, string> = {
  xray: 'Xray',
  'sing-box': 'sing-box',
  mtg: 'mtg',
  amneziawg: 'AmneziaWG',
  mihomo: 'mihomo',
  trusttunnel: 'TrustTunnel',
  dnstt: 'dnstt',
  slipstream: 'Slipstream',
  vaydns: 'VayDNS',
};
export const engineName = (e: string) => ENGINE_NAME[e] ?? e;
export const ENGINES: EngineName[] = ['xray', 'sing-box', 'mtg', 'amneziawg', 'mihomo', 'trusttunnel', 'dnstt', 'slipstream', 'vaydns'];
/**
 * Engines whose status the UI shows (dashboard core card, logs picker).
 * The other engines still run in the backend; they are only hidden here.
 */
export const VISIBLE_ENGINES: EngineName[] = ['xray'];

export const isV2 = (p: Protocol) => p === 'vless' || p === 'vmess' || p === 'trojan' || p === 'shadowsocks';
export const isQuic = (p: Protocol) => p === 'hysteria' || p === 'tuic' || p === 'masque';
/** TLS with a panel certificate but over TCP (sing-box): AnyTLS, NaiveProxy. */
export const isTcpTls = (p: Protocol) => p === 'anytls' || p === 'naive';
/** Always TLS with a panel certificate (mirrors the server's TLSRequired). */
export const tlsRequired = (p: Protocol) => isQuic(p) || isTcpTls(p) || p === 'hysteria1' || p === 'trusttunnel';
/** sing-box protocols run on the main server only. */
export const isSingbox = (p: Protocol) => engineOf(p) === 'sing-box';
/** Protocols served by sing-box, mihomo or the TrustTunnel endpoint: main server only. */
export const mainOnly = (p: Protocol) => ['sing-box', 'mihomo', 'trusttunnel', 'dnstt', 'slipstream', 'vaydns'].includes(engineOf(p));
/** DNS tunnels (mirrors inbounds.IsDNSTunnel): share port 53 through the panel's DNS router. */
export const isDnsTunnel = (p: Protocol) => p === 'dnstt' || p === 'noizdns' || p === 'slipstream' || p === 'vaydns';
/** DNS tunnels with a Noise key pair (Slipstream uses a certificate instead). */
export const dnsKeys = (p: Protocol) => p === 'dnstt' || p === 'noizdns' || p === 'vaydns';
/** VayDNS record types (mirrors inbounds.VayDNSRecordTypes). */
export const VAYDNS_RECORDS = ['txt', 'null', 'cname', 'a', 'aaaa', 'mx', 'ns', 'srv', 'caa'];
/** Resolvers a DNS tunnel's links start with (mirrors inbounds.DNSResolverDefault). */
export const DNS_RESOLVERS = ['8.8.8.8:53', '1.1.1.1:53'];
/** ns.<parent> for a tunnel domain ("" when it has fewer than three labels). */
export function suggestNsHost(domain: string): string {
  const d = domain.trim().toLowerCase().replace(/\.$/, '');
  const i = d.indexOf('.');
  if (i < 0 || !d.slice(i + 1).includes('.')) return '';
  return 'ns.' + d.slice(i + 1);
}
/** name is domain or below it. */
export const inDomain = (name: string, domain: string) => name === domain || name.endsWith('.' + domain);
/** Short first labels suggested for a new tunnel domain (mirrors inbounds.DNSShortLabels). */
export const DNS_SHORT_LABELS = ['t', 'n', 's', 'v', 'd', 'x', 'a', 'b', 'c', 'e', 'f', 'g', 'h', 'k', 'm', 'p', 'q', 'r', 'u', 'w', 'y', 'z'];
/** A short free subdomain of parent that overlaps none of the taken tunnel domains and is not the NS host (mirrors inbounds.SuggestDNSDomain). */
export function suggestDnsDomain(parent: string, taken: string[], nsHost: string): string {
  const p = parent.trim().toLowerCase().replace(/\.$/, '');
  if (!p) return '';
  for (const l of DNS_SHORT_LABELS) {
    const d = `${l}.${p}`;
    if (d === nsHost || inDomain(nsHost, d)) continue;
    if (taken.some((t) => t && (inDomain(d, t) || inDomain(t, d)))) continue;
    return d;
  }
  return '';
}
/** What an inbound of the protocol cannot do (mirrors inbounds.Limits; ids are i18n keys under lim.*). */
export type LimitId = 'no_speed_limit' | 'h3_counted_late' | 'ipv4_only' | 'tcp_only' | 'no_share_link' | 'no_client_ip' | 'client_slipnet' | 'client_slipnet_slipstream' | 'slow' | 'needs_ns' | 'needs_root' | 'main_only';
export function protoLimits(p: Protocol, ib?: { listen?: string; settings?: Partial<InboundSettings> | null }): LimitId[] {
  let out: LimitId[] = [];
  if (p === 'trusttunnel') out = ['no_speed_limit', 'h3_counted_late', 'ipv4_only'];
  else if (p === 'mieru') out = ['tcp_only'];
  else if (p === 'shadowquic') out = ['no_share_link'];
  else if (p === 'dnstt' || p === 'noizdns' || p === 'vaydns') out = ['no_client_ip', 'no_speed_limit', 'client_slipnet', 'slow', 'needs_ns', 'needs_root'];
  else if (p === 'slipstream') out = ['no_client_ip', 'no_speed_limit', 'client_slipnet_slipstream', 'slow', 'needs_ns', 'needs_root'];
  if (['hysteria1', 'mieru', 'shadowquic', 'trusttunnel', 'dnstt', 'noizdns', 'slipstream', 'vaydns'].includes(p)) out.push('main_only');
  if (ib) {
    // Refine by the inbound's own settings: HTTP/2 only counts live; an IPv6 listen address serves IPv6.
    if (ib.settings?.upstream === 'http2') out = out.filter((x) => x !== 'h3_counted_late');
    if ((ib.listen ?? '').includes(':')) out = out.filter((x) => x !== 'ipv4_only');
  }
  return out;
}
/** Mieru client multiplexing levels (mirrors inbounds.MieruMultiplexing). */
export const MIERU_MUX = ['MULTIPLEXING_OFF', 'MULTIPLEXING_LOW', 'MULTIPLEXING_MIDDLE', 'MULTIPLEXING_HIGH'];
/** TrustTunnel HTTP versions (mirrors inbounds.TTUpstreams). */
export const TT_UPSTREAMS = ['http2', 'http3', 'both'] as const;
/** ShadowTLS inner Shadowsocks 2022 ciphers (multi-user). */
export const STLS_METHODS = ['2022-blake3-aes-128-gcm', '2022-blake3-aes-256-gcm'];
/** sing-box's default AnyTLS padding scheme (what an empty scheme means). */
export const ANYTLS_PADDING = ['stop=8', '0=30-30', '1=100-400', '2=400-500,c,500-1000,c,500-1000,c,500-1000,c,500-1000', '3=9-9,500-1000', '4=500-1000', '5=500-1000', '6=500-1000', '7=500-1000'];
export const isWG = (p: Protocol) => p === 'wireguard' || p === 'amneziawg';
export const hasUsers = (p: Protocol) => p !== 'tunnel' && p !== 'tun';
/** Users sign in with a proxy username/password (custom per user when set). */
export const isProxyLogin = (p: string) => p === 'http' || p === 'mixed' || p === 'socks';
export const hasPort = (p: Protocol) => p !== 'tun';
/** Inbounds a node can run: Xray-core ones (except TUN), AmneziaWG and MTProto. */
export const nodeCapable = (p: Protocol) => (engineOf(p) === 'xray' && p !== 'tun') || p === 'amneziawg' || p === 'mtproto';
/** The node agent capability a protocol needs ('' = every agent runs it). */
export const nodeCap = (p: Protocol): string => (p === 'amneziawg' ? 'amneziawg' : p === 'mtproto' ? 'mtproto' : '');
/** A reached node whose agent is too old for this protocol (agents before v0.3.8). */
export const nodeTooOld = (p: Protocol, st: { version: string; caps?: string[] | null }) => {
  const c = nodeCap(p);
  return !!c && !!st.version && !(st.caps ?? []).includes(c);
};
export const sniffingApplies = (p: Protocol) => !(p === 'tun' || p === 'tunnel' || p === 'amneziawg' || p === 'mtproto');
/** protocols that need root-level network capability on the host */
export const needsNetAdmin = (p: Protocol) => p === 'tun' || p === 'amneziawg';

/** Which socket types an inbound listens on (mirrors the server's Transports). */
export function transportsOf(d: Pick<InboundInput, 'protocol' | 'network' | 'tls' | 'settings'> & { advanced?: InboundInput['advanced'] }): { tcp: boolean; udp: boolean } {
  const s = d.settings;
  switch (d.protocol) {
    case 'vless':
    case 'vmess':
    case 'trojan':
      if (d.network === 'kcp') return { tcp: false, udp: true };
      return { tcp: true, udp: d.network === 'xhttp' && !!d.tls?.alpn.includes('h3') };
    case 'shadowsocks':
      // UDP on RAW unless switched off; other transports carry it in their stream.
      if (d.network === 'kcp') return { tcp: false, udp: true };
      return { tcp: true, udp: (d.network === 'tcp' && !d.advanced?.ss?.no_udp) || (d.network === 'xhttp' && !!d.tls?.alpn.includes('h3')) };
    case 'hysteria':
    case 'tuic':
    case 'wireguard':
    case 'amneziawg':
      return { tcp: false, udp: true };
    case 'masque': {
      const a = d.tls?.alpn?.length ? d.tls.alpn : ['h3'];
      return { tcp: a.includes('h2'), udp: a.includes('h3') };
    }
    case 'mixed':
    case 'socks':
      return { tcp: true, udp: !!s?.udp };
    case 'shadowtls':
    case 'anytls':
    case 'naive':
    case 'mieru':
      return { tcp: true, udp: false };
    case 'hysteria1':
    case 'shadowquic':
      return { tcp: false, udp: true };
    case 'dnstt':
    case 'noizdns':
    case 'slipstream':
    case 'vaydns':
      // the DNS router answers on both
      return { tcp: true, udp: true };
    case 'trusttunnel': {
      const u = s?.upstream || 'both';
      return { tcp: u !== 'http3', udp: u !== 'http2' };
    }
    case 'tunnel': {
      const n = s?.tunnel_network || 'tcp';
      return { tcp: n.includes('tcp'), udp: n.includes('udp') };
    }
    case 'tun':
      return { tcp: false, udp: false };
    default:
      return { tcp: true, udp: false };
  }
}

export function transportLabel(tr: { tcp: boolean; udp: boolean }) {
  if (tr.tcp && tr.udp) return 'TCP+UDP';
  if (tr.udp) return 'UDP';
  if (tr.tcp) return 'TCP';
  return '';
}

export const emptySettings = (): InboundSettings => ({
  obfs_password: '',
  up_mbps: 0,
  down_mbps: 0,
  congestion: '',
  private_key: '',
  public_key: '',
  address: '',
  dns: [],
  keepalive: 0,
  awg: null,
  mtu: 0,
  udp: false,
  no_auth: false,
  target_address: '',
  target_port: 0,
  tunnel_network: '',
  tun_name: '',
  gateway: [],
  routes: [],
  faketls_domain: '',
  pool: [],
  path: '',
  hop_ports: '',
  hop_interval: 0,
  handshake_server: '',
  handshake_port: 0,
  padding_scheme: [],
  multiplexing: '',
  upstream: '',
  domain: '',
  ns_host: '',
  record_type: '',
  resolvers: [],
});

/** Fill settings fields an older server (or a partial object) may lack. */
export const withSettings = (s: Partial<InboundSettings> | null | undefined): InboundSettings => {
  const base = emptySettings();
  const out = { ...base, ...(s ?? {}) } as InboundSettings;
  for (const k of ['dns', 'gateway', 'routes', 'pool', 'padding_scheme', 'resolvers'] as const) if (!Array.isArray(out[k])) out[k] = [];
  return out;
};

/**
 * A typical port for the protocol, shown only as a placeholder hint. A new
 * inbound never starts with a port: the admin always types one in.
 */
export function portHint(p: Protocol): string {
  switch (p) {
    case 'vless':
    case 'trojan':
    case 'hysteria':
    case 'tuic':
    case 'masque':
    case 'shadowtls':
    case 'anytls':
    case 'naive':
    case 'trusttunnel':
    case 'hysteria1':
    case 'shadowquic':
      return '443';
    case 'wireguard':
      return '51820';
    case 'amneziawg':
      return '51821';
    case 'http':
      return '8080';
    case 'mixed':
    case 'socks':
      return '1080';
    case 'dnstt':
    case 'noizdns':
    case 'slipstream':
    case 'vaydns':
      return '53';
    case 'tun':
      return '';
    default:
      return '2096';
  }
}

export const SS_METHODS = ['2022-blake3-aes-128-gcm', '2022-blake3-aes-256-gcm', 'aes-128-gcm', 'aes-256-gcm', 'chacha20-ietf-poly1305'];
export const MASQUE_PATH = '/.well-known/masque/ip/{target}/{ipproto}/';
export const emptyTls = () => ({ cert_id: null, sni: '', alpn: ['h2', 'http/1.1'], fingerprint: 'chrome', allow_insecure: false });
export const quicTls = (alpn = ['h3']) => ({ cert_id: null, sni: '', alpn, fingerprint: 'chrome', allow_insecure: false });
export const emptyReality = () => ({ dest: 'www.microsoft.com:443', server_names: ['www.microsoft.com'], private_key: '', public_key: '', short_ids: [] as string[], fingerprint: 'chrome', spider_x: '/' });

export const emptyVlessEnc = (): VlessEnc => ({ enabled: false, auth: 'x25519', mode: 'native', rtt: '0rtt', ticket_seconds: 600, private_key: '', public_key: '' });

/*
 * Wizard choices. The Go side (panel/internal/inbounds/rules.go) has the same
 * table; tests/wizardRules.test.ts checks both against
 * panel/internal/inbounds/testdata/wizard_rules.json.
 */
export const NETWORKS: Network[] = ['tcp', 'ws', 'grpc', 'httpupgrade', 'xhttp', 'kcp'];
/** Transports Reality can carry. */
export const REALITY_NETWORKS: Network[] = ['tcp', 'grpc', 'xhttp'];
export const TLS_ALPNS = ['h3', 'h2', 'http/1.1'];
export const MASQUE_ALPNS = ['h3', 'h2'];
export const XHTTP_MODES = ['auto', 'packet-up', 'stream-up', 'stream-one'];
export const GRPC_MODES = ['gun', 'multi'];
export const TUIC_CONGESTIONS = ['bbr', 'cubic', 'new_reno'];
export const TUNNEL_NETWORKS = ['tcp', 'udp', 'tcp,udp'];
// Reality only works with these client fingerprints (checked with Xray 26.10.31).
export const REALITY_FPS = ['chrome', 'firefox', 'safari'];
export const ENC_AUTHS: VlessEnc['auth'][] = ['x25519', 'mlkem768'];
export const ENC_MODES: VlessEnc['mode'][] = ['native', 'xorpub', 'random'];
export const ENC_RTTS: VlessEnc['rtt'][] = ['0rtt', '1rtt'];
/** Transports the admin can pick for a protocol ([] = no choice). */
export const networksOf = (p: Protocol): Network[] => (isV2(p) ? NETWORKS : []);
/** Reality: VLESS or Trojan over RAW (tcp), gRPC or XHTTP. */
export const realityAllowed = (d: Pick<InboundInput, 'protocol' | 'network'>) => (d.protocol === 'vless' || d.protocol === 'trojan') && (REALITY_NETWORKS as string[]).includes(d.network);
/** Securities the admin can pick for a protocol over a transport. */
export function securitiesOf(p: Protocol, network: InboundInput['network'] | ''): Security[] {
  if (isV2(p)) return network !== '' && realityAllowed({ protocol: p, network }) ? ['none', 'tls', 'reality'] : ['none', 'tls'];
  if (p === 'http') return ['none', 'tls'];
  if (tlsRequired(p)) return ['tls'];
  return ['none'];
}

/** Vision (xtls-rprx-vision) can be chosen: VLESS with encryption on any transport, or VLESS over tcp with TLS/Reality. */
export const flowAllowed = (d: Pick<InboundInput, 'protocol' | 'network' | 'security' | 'vless_encryption'>) =>
  d.protocol === 'vless' && (!!d.vless_encryption?.enabled || (d.network === 'tcp' && d.security !== 'none'));

/** The form of a fresh inbound of this protocol. The port is always empty (0). */
export function inboundDefaults(p: Protocol): InboundInput {
  const base: InboundInput = {
    remark: '',
    enabled: true,
    protocol: p,
    port: 0,
    listen: '',
    network: 'tcp',
    security: 'none',
    tls: null,
    reality: null,
    transport: { path: '', host: '', service_name: '', mode: '' },
    flow: '',
    ss_method: '',
    sniffing: sniffingApplies(p),
    address_override: '',
    settings: emptySettings(),
    node_ids: [],
    serve_main: true,
    tunnel_id: 0,
    tunnel_port: 0,
  };
  const st = (x: Partial<InboundSettings>) => ({ ...base.settings, ...x });
  switch (p) {
    case 'vless':
      return { ...base, security: 'reality', reality: emptyReality(), flow: 'xtls-rprx-vision', vless_encryption: emptyVlessEnc() };
    case 'vmess':
      return { ...base, network: 'ws', transport: { ...base.transport, path: '/ws' } };
    case 'trojan':
      return { ...base, security: 'tls', tls: emptyTls() };
    case 'shadowsocks':
      return { ...base, ss_method: SS_METHODS[0] };
    case 'hysteria':
      return { ...base, security: 'tls', tls: quicTls() };
    case 'tuic':
      return { ...base, security: 'tls', tls: quicTls(), settings: st({ congestion: 'bbr' }) };
    case 'masque':
      return { ...base, security: 'tls', tls: quicTls(), settings: st({ pool: ['10.14.0.1/24', 'fd14::1/64'], mtu: 1280, path: MASQUE_PATH }) };
    case 'wireguard':
    case 'amneziawg':
      return { ...base, settings: st({ dns: ['1.1.1.1', '8.8.8.8'], mtu: 1420, keepalive: 25 }) };
    case 'tun':
      return { ...base, settings: st({ tun_name: 'veilon-tun', gateway: ['10.77.0.1/24'], routes: [], mtu: 1500 }) };
    case 'mixed':
    case 'socks':
      return { ...base, settings: st({ udp: true }) };
    case 'tunnel':
      return { ...base, settings: st({ tunnel_network: 'tcp', target_port: 0 }) };
    case 'mtproto':
      return { ...base, settings: st({ faketls_domain: 'www.cloudflare.com' }) };
    case 'shadowtls':
      return { ...base, ss_method: STLS_METHODS[0], settings: st({ handshake_server: 'www.microsoft.com', handshake_port: 443 }) };
    case 'anytls':
      return { ...base, security: 'tls', tls: quicTls([]) };
    case 'naive':
      return { ...base, security: 'tls', tls: quicTls(['h2', 'http/1.1']) };
    case 'hysteria1':
      return { ...base, security: 'tls', tls: quicTls(['hysteria']), settings: st({ up_mbps: 100, down_mbps: 100 }) };
    case 'trusttunnel':
      return { ...base, security: 'tls', tls: quicTls([]), settings: st({ upstream: 'both' }) };
    case 'mieru':
      return { ...base, settings: st({ multiplexing: 'MULTIPLEXING_LOW' }) };
    case 'shadowquic':
      return { ...base, settings: st({ handshake_server: 'www.cloudflare.com', handshake_port: 443, congestion: 'bbr' }) };
    case 'dnstt':
    case 'noizdns':
      return { ...base, settings: st({ mtu: 1232, resolvers: [...DNS_RESOLVERS] }) };
    case 'vaydns':
      return { ...base, settings: st({ mtu: 1232, record_type: 'txt', resolvers: [...DNS_RESOLVERS] }) };
    case 'slipstream':
      return { ...base, settings: st({ resolvers: [...DNS_RESOLVERS] }) };
    default:
      return base;
  }
}
