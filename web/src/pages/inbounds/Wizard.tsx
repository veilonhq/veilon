import { AlertTriangle, ArrowLeft, ArrowRight, Check, KeyRound, Loader2, Lock, ShieldCheck, ShieldOff, Shuffle, Sparkles } from 'lucide-react';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { genRealityKeys, genVlessEncKeys, genWgKeys, useCerts, useInbounds, useNodes, useSaveInbound, useSettings, useTunnels } from '@/api/hooks';
import { carries, realIPWhy, tunnelHolder } from '@/lib/tunnels';
import { ApiError } from '@/api/client';
import { hopClash, portClash, type HopClash, type PortClash } from '@/lib/portConflict';
import type { AwgParams, Inbound, InboundAdvanced, InboundInput, InboundSettings, Network, Protocol, Security, VlessEnc, VNode } from '@/api/types';
import { Sheet } from '@/components/Overlay';
import { Select } from '@/components/Select';
import { CopyButton, Field, Switch } from '@/components/misc';
import { useI18n, type MessageKey } from '@/i18n';
import {
  PROTOCOL_GROUPS,
  MASQUE_PATH,
  SS_METHODS,
  emptyReality,
  emptySettings,
  emptyTls,
  emptyVlessEnc,
  flowAllowed as canFlow,
  inboundDefaults,
  nodeCapable,
  nodeTooOld,
  portHint,
  quicTls,
  engineName,
  engineOf,
  hasPort,
  hasUsers,
  mainOnly,
  MIERU_MUX,
  TT_UPSTREAMS,
  VAYDNS_RECORDS,
  dnsKeys,
  inDomain,
  isDnsTunnel,
  suggestNsHost,
  suggestDnsDomain,
  isTcpTls,
  isV2,
  tlsRequired,
  ANYTLS_PADDING,
  STLS_METHODS,
  isWG,
  needsNetAdmin,
  protoName,
  sniffingApplies,
  transportLabel,
  transportsOf,
  withSettings,
  GRPC_MODES,
  MASQUE_ALPNS,
  REALITY_FPS,
  TLS_ALPNS,
  TUIC_CONGESTIONS,
  XHTTP_MODES,
  networksOf,
  realityAllowed,
  securitiesOf,
} from '@/lib/protocols';
import { toast } from '@/store/feedback';
import { ProtoGlyph } from './ProtoGlyph';
import { ConnectionAdvanced, SecurityAdvanced, advErrors } from './AdvancedSections';
import { TLS_FPS, cleanAdvanced, ltrIso, xrayNeeds, xrayNeedsIso, xrayServerWarnings } from '@/lib/advanced';
import { useXrayInfo } from '@/api/xray';
import { DnsSetup } from './DnsSetup';
import { LimitsNote } from './LimitsNote';
import { PortCheck } from './PortCheck';
import s from './Inbounds.module.css';

const SECURITIES: Security[] = ['none', 'tls', 'reality'];
const FPS = TLS_FPS;
const ALPNS = TLS_ALPNS;

type StepId = 'protocol' | 'connection' | 'security' | 'keys' | 'dns' | 'review';
const STEP_LABEL: Record<StepId, MessageKey> = {
  protocol: 'inb.step.protocol',
  connection: 'inb.step.connection',
  security: 'inb.step.security',
  keys: 'inb.step.keys',
  dns: 'inb.step.dns',
  review: 'inb.step.review',
};
function stepsFor(p: Protocol): StepId[] {
  if (isV2(p) || tlsRequired(p) || p === 'http') return ['protocol', 'connection', 'security', 'review'];
  if (isWG(p)) return ['protocol', 'connection', 'keys', 'review'];
  if (isDnsTunnel(p)) return ['protocol', 'connection', 'dns', 'review'];
  return ['protocol', 'connection', 'review'];
}

const defaults = inboundDefaults;

export { realityAllowed };

function toInput(ib: Inbound): InboundInput {
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  const { id, user_count, created_at, on_main, host_count, ...rest } = ib;
  return {
    ...rest,
    node_ids: rest.node_ids ?? [],
    serve_main: rest.serve_main ?? true,
    settings: withSettings(rest.settings),
    vless_encryption: rest.protocol === 'vless' ? { ...emptyVlessEnc(), ...(rest.vless_encryption ?? {}) } : null,
    advanced: rest.advanced ?? null,
  };
}

/** Strip fields that do not apply to the protocol before sending. */
function toBody(d0: InboundInput): InboundInput {
  // Placement: no nodes (or a protocol a node cannot run) = main server.
  const d = !nodeCapable(d0.protocol) || !d0.node_ids.length ? { ...d0, node_ids: [], serve_main: true } : d0;
  const p = d.protocol;
  if (isV2(p)) {
    const r = d.reality && !REALITY_FPS.includes(d.reality.fingerprint) ? { ...d.reality, fingerprint: 'chrome' } : d.reality;
    return { ...d, reality: r, settings: emptySettings(), vless_encryption: p === 'vless' ? d.vless_encryption ?? null : null, advanced: cleanAdvanced(d) };
  }
  const b: InboundInput = { ...d, network: 'tcp', transport: { path: '', host: '', service_name: '', mode: '' }, flow: '', ss_method: p === 'shadowtls' ? d.ss_method : '', reality: null, vless_encryption: null };
  if (tlsRequired(p)) b.security = 'tls';
  else if (p === 'http') {
    if (b.security !== 'tls') b.tls = null;
    if (b.security === 'reality') b.security = 'none';
  } else {
    b.security = 'none';
    b.tls = null;
  }
  if (!sniffingApplies(p)) b.sniffing = false;
  if (!hasPort(p)) {
    b.port = 0;
    b.listen = '';
  }
  b.advanced = cleanAdvanced(b);
  return b;
}

/* ---------- validation helpers (mirror the server) ---------- */
const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/;
const HOST = /^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}$/;
const IFACE = /^[a-zA-Z][a-zA-Z0-9_-]{0,14}$/;
const isIP = (x: string) => IPV4.test(x) || (x.includes(':') && /^[0-9a-fA-F:.]+$/.test(x));
function cidr(x: string): { v4: boolean; bits: number } | null {
  const m = /^(.+)\/(\d{1,3})$/.exec(x.trim());
  if (!m) return null;
  const bits = Number(m[2]);
  if (IPV4.test(m[1])) return bits <= 32 ? { v4: true, bits } : null;
  if (m[1].includes(':') && /^[0-9a-fA-F:]+$/.test(m[1])) return bits <= 128 ? { v4: false, bits } : null;
  return null;
}
const between = (n: number, min: number, max: number) => Number.isFinite(n) && n >= min && n <= max;
const PADDING = /^(stop=\d{1,3}|\d{1,3}=(\d{1,5}-\d{1,5}|c)(,(\d{1,5}-\d{1,5}|c))*)$/;
const toLatin = (x: string) => x.replace(/[۰-۹]/g, (c) => String(c.charCodeAt(0) - 0x6f0)).replace(/[٠-٩]/g, (c) => String(c.charCodeAt(0) - 0x660));
/** Port hopping ranges (mirrors inbounds.ParseHopPorts): the message key of the first problem, or null. */
function hopError(raw: string, port: number): MessageKey | null {
  const v = toLatin(raw).replace(/،/g, ',').replace(/\s/g, '').replace(/:/g, '-');
  if (!v) return null;
  const parts = v.split(',').filter(Boolean);
  if (parts.length > 4) return 'inb.hopTooMany';
  const rs: [number, number][] = [];
  for (const x of parts) {
    const m = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(x);
    if (!m) return 'inb.hopInvalid';
    const a = Number(m[1]);
    const b = m[2] ? Number(m[2]) : a;
    if (a < 1024 || b > 65535 || a > b) return 'inb.hopInvalid';
    rs.push([a, b]);
  }
  rs.sort((x, y) => x[0] - y[0]);
  for (let i = 1; i < rs.length; i++) if (rs[i][0] <= rs[i - 1][1]) return 'inb.hopOverlap';
  void port;
  return null;
}

/** Comma separated list field that keeps what the user is typing. */
function CsvInput({ value, onChange, placeholder, invalid }: { value: string[]; onChange: (v: string[]) => void; placeholder?: string; invalid?: boolean }) {
  const [text, setText] = useState(value.join(', '));
  useEffect(() => {
    const parsed = text
      .split(',')
      .map((x) => x.trim())
      .filter(Boolean);
    if (parsed.join(',') !== value.join(',')) setText(value.join(', '));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);
  return (
    <input
      className="input ltr mono"
      value={text}
      placeholder={placeholder}
      aria-invalid={invalid || undefined}
      spellCheck={false}
      autoCapitalize="none"
      onChange={(e) => {
        setText(e.target.value);
        onChange(
          e.target.value
            .split(',')
            .map((x) => x.trim())
            .filter(Boolean),
        );
      }}
    />
  );
}

function NumInput({ value, onChange, min, max, placeholder, invalid }: { value: number; onChange: (n: number) => void; min?: number; max?: number; placeholder?: string; invalid?: boolean }) {
  return (
    <input
      className="input num ltr"
      type="number"
      inputMode="numeric"
      min={min}
      max={max}
      value={Number.isFinite(value) ? value : ''}
      placeholder={placeholder}
      aria-invalid={invalid || undefined}
      onChange={(e) => onChange(e.target.value === '' ? 0 : Number(e.target.value))}
    />
  );
}

export function InboundWizard({ open, onClose, editing }: { open: boolean; onClose: () => void; editing: Inbound | null }) {
  const { t, n, date, lang } = useI18n();
  const [step, setStep] = useState(0);
  const [dir, setDir] = useState(1);
  const [d, setD] = useState<InboundInput>(defaults('vless'));
  const [genBusy, setGenBusy] = useState(false);
  const [showErr, setShowErr] = useState(false);
  const [serverErr, setServerErr] = useState<string | null>(null);
  const certs = useCerts();
  const save = useSaveInbound();
  const allInbounds = useInbounds();
  const panelSettings = useSettings();
  const nodesQ = useNodes();
  const nodes: VNode[] = nodesQ.data ?? [];
  const tunnelsQ = useTunnels(nodes.length > 0);
  // Tunnels an inbound of this protocol can run behind (its exit server must be able to run it).
  const tunnels = (tunnelsQ.data ?? []).filter((x) => x.exit_node_id === 0 || nodeCapable(d.protocol));
  const viaTunnel = d.tunnel_id ? (tunnelsQ.data ?? []).find((x) => x.id === d.tunnel_id) ?? null : null;
  // Whether this inbound would see its clients' real IP through the tunnel.
  const tunnelRealIP = viaTunnel ? realIPWhy(viaTunnel, { xray: engineOf(d.protocol) === 'xray', users: hasUsers(d.protocol), tcp: transportsOf(d).tcp }) : '';
  const mainXray = useXrayInfo(false).data?.status.version;
  // "where it runs": main server, or nodes (multi-select). Inbounds placed
  // on a node by an older version also keep the main server; that is shown
  // as a switch only for them.
  const [onNodes, setOnNodes] = useState(false);
  const legacyBoth = !!editing && editing.serve_main && (editing.node_ids?.length ?? 0) > 0;

  useEffect(() => {
    if (!open) return;
    setStep(editing ? 1 : 0);
    setD(editing ? toInput(editing) : defaults('vless'));
    setOnNodes(!!editing && (editing.node_ids?.length ?? 0) > 0);
    setShowErr(false);
    setServerErr(null);
  }, [open, editing]);

  const steps = stepsFor(d.protocol);
  const last = steps.length - 1;
  const stepId = steps[Math.min(step, last)];
  const p = d.protocol;
  const patch = (x: Partial<InboundInput>) => setD((v) => ({ ...v, ...x }));
  const patchS = (x: Partial<InboundSettings>) => setD((v) => ({ ...v, settings: { ...v.settings, ...x } }));
  const patchT = (x: Partial<InboundInput['transport']>) => setD((v) => ({ ...v, transport: { ...v.transport, ...x } }));
  // A short free tunnel subdomain next to the other DNS tunnels' domains,
  // offered while the domain is empty or one of them already uses it (it
  // needs its own NS record to the same NS host; the A record is shared).
  const dnsSuggest = useMemo(() => {
    if (!isDnsTunnel(p)) return null;
    const others = (allInbounds.data ?? []).filter((x) => x.id !== editing?.id && isDnsTunnel(x.protocol) && x.settings?.domain);
    if (!others.length) return null;
    const dom = (d.settings.domain ?? '').trim().toLowerCase().replace(/\.$/, '');
    const taken = others.map((x) => x.settings!.domain!);
    if (dom && !taken.some((x) => inDomain(dom, x) || inDomain(x, dom))) return null;
    const o = others[0];
    const ns = o.settings?.ns_host || suggestNsHost(o.settings!.domain!);
    const parent = dom && suggestNsHost(dom) ? dom.slice(dom.indexOf('.') + 1) : o.settings!.domain!.slice(o.settings!.domain!.indexOf('.') + 1);
    const sug = suggestDnsDomain(parent, taken, ns);
    return sug ? { domain: sug, ns } : null;
  }, [p, allInbounds.data, editing?.id, d.settings.domain]);
  const patchTls = (x: Partial<NonNullable<InboundInput['tls']>>) => setD((v) => ({ ...v, tls: { ...(v.tls ?? (tlsRequired(v.protocol) ? quicTls() : emptyTls())), ...x } }));
  const patchReality = (x: Partial<NonNullable<InboundInput['reality']>>) => setD((v) => ({ ...v, reality: { ...(v.reality ?? emptyReality()), ...x } }));
  const setAdv = (fn: (a: InboundAdvanced) => InboundAdvanced) => setD((v) => ({ ...v, advanced: fn(v.advanced ?? {}) }));
  const patchAwg = (x: Partial<AwgParams>) => setD((v) => ({ ...v, settings: { ...v.settings, awg: { ...(v.settings.awg ?? { jc: 4, jmin: 40, jmax: 70, s1: 0, s2: 0, h1: 1, h2: 2, h3: 3, h4: 4 }), ...x } } }));

  const pickProtocol = (np: Protocol) => setD((x) => ({ ...defaults(np), remark: x.remark, port: hasPort(np) ? x.port : 0, node_ids: x.node_ids, serve_main: x.serve_main, tunnel_id: x.tunnel_id, tunnel_port: x.tunnel_port }));
  const setNetwork = (net: Network) => {
    setD((x) => {
      const next = { ...x, network: net };
      if (x.security === 'reality' && !realityAllowed(next)) {
        next.security = 'tls';
        next.reality = null;
        next.tls = x.tls ?? emptyTls();
      }
      if (!canFlow(next)) next.flow = '';
      if ((net === 'ws' || net === 'httpupgrade' || net === 'xhttp') && !x.transport.path) next.transport = { ...x.transport, path: '/' + net };
      if (net === 'grpc' && !x.transport.service_name) next.transport = { ...x.transport, service_name: 'grpc', mode: 'gun' };
      if (net === 'xhttp' && !x.transport.mode) next.transport = { ...next.transport, mode: 'auto' };
      // mKCP cannot carry Reality.
      if (net === 'kcp' && x.security === 'reality') {
        next.security = 'none';
        next.reality = null;
      }
      return next;
    });
  };
  const setSecurity = (sec: Security) => {
    setD((x) => ({
      ...x,
      security: sec,
      tls: sec === 'tls' ? x.tls ?? emptyTls() : null,
      reality: sec === 'reality' ? x.reality ?? emptyReality() : null,
      flow: canFlow({ ...x, security: sec }) ? x.flow : '',
    }));
  };

  const genReality = async () => {
    setGenBusy(true);
    try {
      const k = await genRealityKeys();
      patchReality({ private_key: k.private_key, public_key: k.public_key, short_ids: [k.short_id] });
      toast.success(t('inb.genKeysDone'));
    } catch (e) {
      toast.error(t('common.error'), (e as Error).message);
    } finally {
      setGenBusy(false);
    }
  };
  const patchEnc = (x: Partial<VlessEnc>) =>
    setD((v) => {
      const enc = { ...(v.vless_encryption ?? emptyVlessEnc()), ...x };
      const next = { ...v, vless_encryption: enc };
      // Turning encryption off can take Vision away (non-tcp, or no TLS/Reality).
      if (!canFlow(next)) next.flow = '';
      return next;
    });
  const genEnc = async (auth: VlessEnc['auth'], quiet = false) => {
    setGenBusy(true);
    try {
      const k = await genVlessEncKeys(auth);
      patchEnc({ auth: k.auth, private_key: k.private_key, public_key: k.public_key });
      if (!quiet) toast.success(t('inb.enc.keysDone'));
    } catch (e) {
      toast.error(t('common.error'), (e as Error).message);
    } finally {
      setGenBusy(false);
    }
  };
  const setEncOn = (on: boolean) => {
    patchEnc({ enabled: on });
    if (on && !d.vless_encryption?.private_key) void genEnc(d.vless_encryption?.auth ?? 'x25519', true);
  };
  const genWg = async (awgOnly = false) => {
    setGenBusy(true);
    try {
      const k = await genWgKeys();
      if (awgOnly) patchS({ awg: k.awg });
      else patchS({ private_key: k.private_key, public_key: k.public_key, ...(p === 'amneziawg' && !d.settings.awg ? { awg: k.awg } : {}) });
      if (!awgOnly) toast.success(t('inb.genWgDone'));
    } catch (e) {
      toast.error(t('common.error'), (e as Error).message);
    } finally {
      setGenBusy(false);
    }
  };

  // Names are unique across inbounds; ports are unique per server (the
  // main server, each node), like the server rule (it answers 409 too).
  // These checks run live while typing; a value the edited inbound already
  // had is never flagged, matching the server.
  const portMsg = (c: PortClash) =>
    c.server === 'main' ? t('inb.portUsedMain', { port: n(d.port, { useGrouping: false }) }) : t('inb.portUsedNode', { port: n(d.port, { useGrouping: false }), name: c.name });
  const hopMsg = (h: HopClash) => {
    const where = h.where.server === 'main' ? t('inb.hopWhereMain') : t('inb.hopWhereNode', { name: h.where.name });
    const key = h.kind === 'overlap' ? 'inb.hopTaken' : h.kind === 'covers' ? 'inb.hopCoversPort' : 'inb.portInHop';
    return t(key, { inbound: h.other, where });
  };
  const dupErrors = useMemo(() => {
    const e: Record<string, string> = {};
    const others = (allInbounds.data ?? []).filter((i) => i.id !== editing?.id);
    const name = d.remark.trim().toLowerCase();
    if (name && (!editing || editing.remark.trim().toLowerCase() !== name)) {
      const o = others.find((i) => i.remark.trim().toLowerCase() === name);
      if (o) e.remark = t('inb.nameTaken', { name: o.remark });
    }
    if (hasPort(p) && d.port >= 1 && d.port <= 65535) {
      // What is sent: "main server" drops the nodes (see submit).
      const placed = viaTunnel
        ? viaTunnel.exit_node_id === 0
          ? { serve_main: true, node_ids: [] as number[] }
          : { serve_main: false, node_ids: [viaTunnel.exit_node_id] }
        : onNodes
          ? { serve_main: d.serve_main, node_ids: d.node_ids }
          : { serve_main: true, node_ids: [] as number[] };
      const reserved = panelSettings.data?.panel_port ? [panelSettings.data.panel_port] : [];
      const c = portClash({ id: editing?.id, port: d.port, protocol: p, ...placed }, others, nodes, reserved, editing);
      if (c) e.port = portMsg(c);
      // Tunnels hold ports too (their forwards, tunnel and probe ports).
      const srvName = (id: number) => (id === 0 ? t('tun.main') : nodes.find((x) => x.id === id)?.name ?? `#${id}`);
      const tl = tunnelsQ.data ?? [];
      if (!e.port)
        for (const srv of [...(placed.serve_main || placed.node_ids.length === 0 ? [0] : []), ...placed.node_ids]) {
          const h = tunnelHolder(tl, srv, d.port, undefined, editing?.id);
          if (h && !(editing && editing.port === d.port && h.inbound)) {
            e.port = h.inbound ? t('tun.portTaken', { port: n(d.port, { useGrouping: false }), server: srvName(srv), what: t('tun.byInbound', { name: h.inbound }) }) : t('inb.portTunnel', { port: n(d.port, { useGrouping: false }), server: srvName(srv), name: h.tunnel });
            break;
          }
        }
      if (viaTunnel) {
        const tp = d.tunnel_port || d.port;
        const l4s = transportsOf(d);
        for (const l4 of ['tcp', 'udp'] as const)
          if (l4s[l4] && !carries(viaTunnel.protocol, viaTunnel.options.transport, l4)) e.tunnel = t('inb.tunnelL4', { name: viaTunnel.name, l4: l4.toUpperCase() });
        const entry = viaTunnel.entry_node_id;
        const others2 = others.filter((o) => o.protocol !== 'tun' && o.port === tp && (entry === 0 ? o.serve_main || !(o.node_ids ?? []).length : (o.node_ids ?? []).includes(entry)));
        const h = tunnelHolder(tl, entry, tp, undefined, editing?.id);
        const own = tp === viaTunnel.probe_port || (tp === viaTunnel.control_port && viaTunnel.protocol !== 'gost') || viaTunnel.forwards.some((f) => !f.inbound_id && f.listen === tp);
        if (tp < 1 || tp > 65535) e.tunnel_port = t('tun.portErr');
        else if (others2.length) e.tunnel_port = t('tun.portTaken', { port: n(tp, { useGrouping: false }), server: srvName(entry), what: t('tun.byInbound', { name: others2[0].remark }) });
        else if (own) e.tunnel_port = t('inb.portTunnel', { port: n(tp, { useGrouping: false }), server: srvName(entry), name: viaTunnel.name });
        else if (h) e.tunnel_port = h.inbound ? t('tun.portTaken', { port: n(tp, { useGrouping: false }), server: srvName(entry), what: t('tun.byInbound', { name: h.inbound }) }) : t('inb.portTunnel', { port: n(tp, { useGrouping: false }), server: srvName(entry), name: h.tunnel });
      }
      // Hysteria 2 hop ranges are locked per server like ports.
      const mine = { id: editing?.id, port: d.port, protocol: p, listen: d.listen.trim(), hop_ports: p === 'hysteria' ? d.settings.hop_ports : '', udp: transportsOf(d).udp, ...placed };
      const theirs = others.map((o) => ({ id: o.id, remark: o.remark, port: o.port, protocol: o.protocol, listen: o.listen, hop_ports: o.settings?.hop_ports ?? '', udp: transportsOf(o).udp, serve_main: o.serve_main, node_ids: o.node_ids ?? [] }));
      const h = hopClash(mine, theirs, nodes);
      if (h && h.field === 'hop') e.hop = hopMsg(h);
      else if (h && !e.port) e.port = hopMsg(h);
    }
    return e;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [allInbounds.data, panelSettings.data, editing, d.remark, d.port, d.listen, d.settings, d.network, d.tls, d.advanced, d.serve_main, d.node_ids, d.tunnel_id, d.tunnel_port, tunnelsQ.data, viaTunnel, onNodes, nodes, p, t, n]);

  const errors = useMemo(() => {
    const e: Record<string, string> = {};
    const st = d.settings;
    const range = (min: number, max: number) => t('inb.range', { min: n(min), max: n(max) });
    if (step >= 1) {
      if (!d.remark.trim()) e.remark = t('form.required');
      if (hasPort(p) && !d.port) e.port = t('inb.portRequired');
      else if (hasPort(p) && !(d.port >= 1 && d.port <= 65535)) e.port = t('inb.portInvalid');
      if (d.listen.trim() && !isIP(d.listen.trim())) e.listen = t('inb.invalidHost');
      if (p === 'hysteria') {
        if (!between(st.up_mbps, 0, 100000)) e.up = range(0, 100000);
        if (!between(st.down_mbps, 0, 100000)) e.down = range(0, 100000);
        const hop = hopError(st.hop_ports, d.port);
        if (hop) e.hop = t(hop);
        if (st.hop_ports.trim() && st.hop_interval !== 0 && !between(st.hop_interval, 5, 3600)) e.hopInterval = range(5, 3600);
      }
      if (p === 'hysteria1') {
        if (!between(st.up_mbps, 1, 100000)) e.up = range(1, 100000);
        if (!between(st.down_mbps, 1, 100000)) e.down = range(1, 100000);
      }
      if (p === 'shadowtls' || p === 'shadowquic') {
        const h = st.handshake_server.trim();
        if (!h) e.handshake = t('form.required');
        else if (!HOST.test(h) && (p === 'shadowquic' || !isIP(h))) e.handshake = t('inb.invalidHost');
        if (!between(st.handshake_port, 1, 65535)) e.handshakePort = t('inb.portInvalid');
      }
      if (p === 'anytls' && st.padding_scheme.length) {
        const lines = st.padding_scheme.map((x) => x.trim()).filter(Boolean);
        if (lines.length && (!/^stop=\d{1,3}$/.test(lines[0]) || lines.some((x) => !PADDING.test(x)))) e.padding = t('inb.paddingInvalid');
      }
      if (isWG(p)) {
        if (st.address.trim()) {
          const c = cidr(st.address);
          if (!c || !c.v4 || c.bits < 16 || c.bits > 30) e.address = t('inb.invalidCidr');
        }
        if (!between(st.mtu, 1280, 1500)) e.mtu = range(1280, 1500);
        if (!between(st.keepalive, 0, 600)) e.keepalive = range(0, 600);
        if (st.dns.some((x) => !isIP(x))) e.dns = t('inb.invalidHost');
      }
      if (p === 'tun') {
        if (!IFACE.test(st.tun_name)) e.tunName = t('inb.tunNameHint');
        if (!between(st.mtu, 576, 9000)) e.mtu = range(576, 9000);
        const g = st.gateway.map(cidr);
        if (!st.gateway.length || g.some((x) => !x) || g.filter((x) => x?.v4).length > 1 || g.filter((x) => x && !x.v4).length > 1) e.gateway = t('inb.gatewayHint');
        if (st.routes.some((x) => !cidr(x))) e.routes = t('inb.invalidCidr');
        else if (st.routes.some((x) => /^0\.0\.0\.0\/0$|^::\/0$/.test(x.trim()))) e.routes = t('inb.noDefaultRoute');
      }
      if (p === 'masque') {
        const g = st.pool.map(cidr);
        if (!st.pool.length || g.some((x) => !x) || g.filter((x) => x?.v4).length > 1 || g.filter((x) => x && !x.v4).length > 1) e.pool = t('inb.poolHint');
        if (!between(st.mtu, 1280, 65535)) e.mtu = range(1280, 65535);
        if (st.path && !st.path.startsWith('/')) e.path = t('inb.invalidHost');
      }
      if (p === 'tunnel') {
        const a = st.target_address.trim();
        if (!a) e.target = t('form.required');
        else if (!isIP(a) && !HOST.test(a) && a !== 'localhost') e.target = t('inb.invalidHost');
        if (!between(st.target_port, 1, 65535)) e.targetPort = t('inb.portInvalid');
      }
      if (p === 'mtproto' && st.faketls_domain && !HOST.test(st.faketls_domain.trim())) e.faketls = t('inb.invalidHost');
      if (isDnsTunnel(p)) {
        const dom = (st.domain ?? '').trim().toLowerCase().replace(/\.$/, '');
        const ns = (st.ns_host ?? '').trim().toLowerCase().replace(/\.$/, '') || suggestNsHost(dom);
        if (!dom) e.dnsDomain = t('form.required');
        else if (!HOST.test(dom) || !suggestNsHost(dom)) e.dnsDomain = t('dns.domainInvalid');
        else if (dom.length > 100) e.dnsDomain = t('dns.domainLong');
        if (dom && ns && (!HOST.test(ns) || inDomain(ns, dom))) e.nsHost = t('dns.nsInvalid');
        const pk = (st.private_key ?? '').trim();
        if (dnsKeys(p) && pk && !/^[0-9a-fA-F]{64}$/.test(pk)) e.dnsKey = t('dns.keyInvalid');
        if (dnsKeys(p) && !between(st.mtu, 256, 4096)) e.dnsMtu = range(256, 4096);
        const rs = st.resolvers ?? [];
        if (rs.length > 16 || rs.some((r) => !IPV4.test(r.replace(/:\d{1,5}$/, '')))) e.resolvers = t('dns.resolversInvalid');
        // Another DNS tunnel already serves this domain (or one inside or above it).
        const o = (allInbounds.data ?? []).find((x) => x.id !== editing?.id && isDnsTunnel(x.protocol) && x.settings?.domain && (inDomain(dom, x.settings.domain) || inDomain(x.settings.domain, dom)));
        if (dom && o) {
          const others = (allInbounds.data ?? []).filter((x) => x.id !== editing?.id && isDnsTunnel(x.protocol) && x.settings?.domain);
          const sug = suggestDnsDomain(dom.slice(dom.indexOf('.') + 1), others.map((x) => x.settings!.domain!), o.settings?.ns_host || ns);
          e.dnsDomain = t('dns.domainTaken', { name: o.remark }) + ' ' + (sug ? t('dns.domainSuggest', { domain: sug }) + ' ' : '') + t('dns.newSubNs', { ns: o.settings?.ns_host || ns });
        }
      }
      Object.assign(e, advErrors(d, 'connection', t));
    }
    if (step >= 2) {
      if (steps.includes('security')) {
        if ((isV2(p) || p === 'http') && d.security === 'tls' && !d.tls?.cert_id) e.cert = t('inb.needCert');
        if (d.security === 'reality') {
          if (!d.reality?.dest) e.dest = t('form.required');
          if (!d.reality?.server_names.length) e.serverNames = t('form.required');
        }
        if (p === 'masque' && !d.tls?.alpn.length) e.alpn = t('form.required');
        if (p === 'naive' && (!d.tls?.cert_id || certs.data?.find((c) => c.id === d.tls?.cert_id)?.source === 'self')) e.cert = t('inb.naiveCert');
        const ve = d.vless_encryption;
        if (p === 'vless' && ve?.enabled && ve.rtt === '0rtt' && !between(ve.ticket_seconds, 1, 86400)) e.ticket = range(1, 86400);
        Object.assign(e, advErrors(d, 'security', t));
      }
      if (p === 'amneziawg' && st.awg) {
        const a = st.awg;
        const hs = [a.h1, a.h2, a.h3, a.h4];
        if (
          !between(a.jc, 0, 128) ||
          a.jmin < 0 ||
          a.jmax > 1280 ||
          a.jmin > a.jmax ||
          !between(a.s1, 0, 1132) ||
          !between(a.s2, 0, 1188) ||
          (a.s1 > 0 && a.s1 + 56 === a.s2) ||
          hs.some((h) => h < 5) ||
          new Set(hs).size !== 4
        )
          e.awg = t('inb.awgRule');
      }
    }
    if (step >= 1 && !d.tunnel_id && onNodes && nodeCapable(p) && nodes.length > 0 && d.node_ids.length === 0) e.nodes = t('inb.pickNodes');
    if (step >= 1) Object.assign(e, dupErrors);
    return e;
  }, [d, step, steps, p, t, n, dupErrors, onNodes, nodes.length, allInbounds.data, editing]);
  // Only errors that belong to steps up to the current one block "next".
  const stepValid = Object.keys(errors).length === 0;

  const next = () => {
    if (!stepValid) {
      setShowErr(true);
      return;
    }
    setShowErr(false);
    setDir(1);
    setStep((x) => Math.min(last, x + 1));
  };
  const back = () => {
    setDir(-1);
    setShowErr(false);
    setStep((x) => Math.max(0, x - 1));
  };
  const submit = () => {
    if (!stepValid) {
      setShowErr(true);
      return;
    }
    setServerErr(null);
    save.mutate(
      {
        id: editing?.id,
        body: toBody(
          viaTunnel
            ? { ...d, node_ids: viaTunnel.exit_node_id ? [viaTunnel.exit_node_id] : [], serve_main: !viaTunnel.exit_node_id, tunnel_port: d.tunnel_port || d.port }
            : onNodes
              ? { ...d, tunnel_id: 0, tunnel_port: 0 }
              : { ...d, node_ids: [], serve_main: true, tunnel_id: 0, tunnel_port: 0 },
        ),
      },
      {
        onSuccess: () => {
          toast.success(editing ? t('inb.saved') : t('inb.created'));
          onClose();
        },
        onError: (e) => {
          // A port conflict names its server; show it in the panel's language.
          const x = e instanceof ApiError ? e.details : undefined;
          if (x?.field === 'tunnel_port') {
            setServerErr((e as Error).message);
          } else if (x?.field === 'port' && x.tunnel) {
            setServerErr(t('inb.portTunnel', { port: n(Number(x.port), { useGrouping: false }), server: x.server === 'main' ? t('tun.main') : String(x.node_name ?? ''), name: String(x.tunnel) }));
          } else if (x?.field === 'port' && (x.server === 'main' || x.server === 'node')) {
            setServerErr(portMsg(x.server === 'main' ? { server: 'main' } : { server: 'node', nodeId: Number(x.node_id), name: String(x.node_name ?? '') }));
          } else if (x?.field === 'hop_ports') {
            setServerErr(t('inb.hopConflict', { inbound: String(x.inbound ?? '') }));
          } else if (e instanceof ApiError && e.code === 'node_agent_old') {
            setServerErr(t('inb.nodeOldErr', { node: String(x?.node_name ?? '') }));
          } else setServerErr((e as Error).message);
        },
      },
    );
  };

  const err = (k: string) => (showErr ? errors[k] : dupErrors[k]);
  const daysLeft = (iso: string) => Math.ceil((new Date(iso).getTime() - Date.now()) / 86_400_000);
  const flowAllowed = canFlow(d);
  const enc = p === 'vless' ? d.vless_encryption ?? emptyVlessEnc() : null;
  const rtl = typeof document !== 'undefined' && document.documentElement.dir === 'rtl';
  const BackIcon = rtl ? ArrowRight : ArrowLeft;
  const NextIcon = rtl ? ArrowLeft : ArrowRight;
  const tr = transportsOf(d);
  const portLabel = tr.tcp && tr.udp ? t('inb.portTcpUdp') : tr.udp ? t('inb.udpPort') : isV2(p) ? t('inb.port') : t('inb.portTcp');

  const certButtons = (
    <div className={s.span2}>
      <span className="field__label">{t('inb.cert')}</span>
      {certs.data && certs.data.length === 0 ? (
        <div className={s.noCert}>
          <span>{t('inb.noCerts')}</span>
          <Link to="/certs" className="btn btn--sm">
            {t('inb.getCert')}
          </Link>
        </div>
      ) : (
        <div className={s.certPick} role="radiogroup" aria-label={t('inb.cert')}>
          {(certs.data ?? []).map((c) => {
            const left = daysLeft(c.not_after);
            return (
              <button
                key={c.id}
                type="button"
                role="radio"
                aria-checked={d.tls?.cert_id === c.id}
                className={`${s.certOpt} ${d.tls?.cert_id === c.id ? s.tileOn : ''}`}
                onClick={() => patchTls({ cert_id: c.id, sni: d.tls?.sni || c.domain })}
              >
                <Lock size={16} />
                <span className={s.certText}>
                  <strong className="ltr">{c.domain}</strong>
                  <small>
                    {date(c.not_after)} · <span className={left < 14 ? s.warnText : undefined}>{t('certs.daysLeft', { n: left })}</span>
                  </small>
                </span>
              </button>
            );
          })}
        </div>
      )}
      {err('cert') && <span className="field__error">{err('cert')}</span>}
    </div>
  );

  // Servers the inbound would run on whose Xray-core is known to be too old for its settings.
  const xrayWarns = (() => {
    if (engineOf(p) !== 'xray') return [];
    const needs = xrayNeeds(toBody(d));
    if (!needs.length) return [];
    const placedNodes = onNodes && nodeCapable(p) ? nodes.filter((x) => d.node_ids.includes(x.id)) : [];
    const servers = [
      ...(!placedNodes.length || (legacyBoth && d.serve_main) ? [{ id: 0, version: mainXray }] : []),
      ...placedNodes.map((x) => ({ id: x.id, version: x.state.xray_version })),
    ];
    return xrayServerWarnings(needs, servers, editing?.xray_too_old);
  })();

  const reviewRows: [string, ReactNode][] = [];
  {
    const st = d.settings;
    if (viaTunnel) {
      reviewRows.push([t('inb.viaTunnel'), `${viaTunnel.name} · ${n(d.tunnel_port || d.port, { useGrouping: false })}`]);
      if (hasUsers(p)) reviewRows.push([t('tun.realIP'), tunnelRealIP ? t('tun.realIPNo') : t('tun.realIPYes')]);
    } else if (nodes.length > 0 && nodeCapable(p)) {
      const picked = onNodes ? nodes.filter((x) => d.node_ids.includes(x.id)).map((x) => x.name) : [];
      reviewRows.push([t('inb.runsOn'), picked.length ? (d.serve_main && legacyBoth ? [t('inb.runMain'), ...picked] : picked).join(lang === 'fa' ? '، ' : ', ') : t('inb.runMain')]);
    }
    reviewRows.push([
      t('inb.engine'),
      <span key="eng" className={s.engineTag} data-engine={engineOf(p)}>
        {engineName(engineOf(p))}
      </span>,
    ]);
    if (isV2(p)) {
      reviewRows.push([t('inb.step.transport'), `${d.network}${d.transport.path ? ` · ${d.transport.path}` : ''}${d.transport.service_name ? ` · ${d.transport.service_name}` : ''}`]);
      reviewRows.push([t('inb.step.security'), `${d.security}${d.tls?.sni ? ` · ${d.tls.sni}` : ''}${d.reality?.server_names[0] ? ` · ${d.reality.server_names[0]}` : ''}`]);
      if (p === 'vless') {
        const e = d.vless_encryption;
        reviewRows.push([
          t('inb.enc.title'),
          e?.enabled ? `${e.auth === 'mlkem768' ? 'ML-KEM-768' : 'X25519'} · ${e.mode} · ${e.rtt === '0rtt' ? `0-RTT ${e.ticket_seconds}s` : '1-RTT'}` : t('inb.enc.off'),
        ]);
      }
      if (d.flow) reviewRows.push([t('inb.flow'), d.flow]);
      if (d.ss_method) reviewRows.push([t('inb.ssMethod'), d.ss_method]);
    }
    if (tlsRequired(p) || p === 'http') {
      const c = certs.data?.find((x) => x.id === d.tls?.cert_id);
      reviewRows.push([t('inb.step.security'), p === 'http' && d.security !== 'tls' ? 'none' : `TLS · ${c ? c.domain : t('inb.selfSignedAuto')}${d.tls?.sni ? ` · ${d.tls.sni}` : ''}`]);
    }
    if (p === 'masque') reviewRows.push(['ALPN', (d.tls?.alpn ?? []).join(', ')]);
    if (p === 'hysteria') {
      if (st.obfs_password) reviewRows.push([t('inb.obfsPassword'), 'salamander']);
      if (st.up_mbps || st.down_mbps) reviewRows.push(['Mbps', `↑ ${st.up_mbps || '—'} · ↓ ${st.down_mbps || '—'}`]);
    }
    if (p === 'hysteria1') {
      if (st.obfs_password) reviewRows.push([t('inb.obfsPassword'), 'xplus']);
      reviewRows.push(['Mbps', `↑ ${st.up_mbps} · ↓ ${st.down_mbps}`]);
    }
    if (isDnsTunnel(p)) {
      reviewRows.push([t('dns.domain'), <span key="dd" className="ltr mono">{st.domain}</span>]);
      reviewRows.push([t('dns.nsHost'), <span key="dn" className="ltr mono">{st.ns_host || suggestNsHost(st.domain ?? '')}</span>]);
      if (dnsKeys(p)) reviewRows.push([t('dns.key'), st.public_key && st.private_key ? <span key="dk" className="ltr mono">{st.public_key.slice(0, 16)}…</span> : t('dns.keyAuto')]);
      if (p === 'vaydns') reviewRows.push([t('dns.recordType'), (st.record_type || 'txt').toUpperCase()]);
      reviewRows.push([t('dns.resolvers'), <span key="dr" className="ltr mono">{(st.resolvers ?? []).join(', ')}</span>]);
    }
    if (p === 'mieru') reviewRows.push([t('inb.mieruMux'), <span key="mx" className="ltr mono">{(st.multiplexing || 'MULTIPLEXING_LOW').replace('MULTIPLEXING_', '').toLowerCase()}</span>]);
    if (p === 'trusttunnel') reviewRows.push([t('inb.ttUpstream'), t(`inb.tt.${st.upstream || 'both'}` as MessageKey)]);
    if (p === 'shadowquic') {
      reviewRows.push([t('inb.sqHandshake'), <span key="sq" className="ltr mono">{`${st.handshake_server}:${st.handshake_port || 443}`}</span>]);
      reviewRows.push([t('inb.congestion'), st.congestion || 'bbr']);
    }
    if (p === 'hysteria') reviewRows.push([t('inb.hopPorts'), st.hop_ports.trim() ? <span className="ltr mono">{st.hop_ports}</span> : t('inb.hopOff')]);
    if (p === 'tuic') reviewRows.push([t('inb.congestion'), st.congestion || 'bbr']);
    if (p === 'shadowtls') {
      reviewRows.push([t('inb.handshake'), <span key="hs" className="ltr mono">{`${st.handshake_server}:${st.handshake_port || 443}`}</span>]);
      reviewRows.push([t('inb.stlsInner'), <span key="ss" className="ltr mono">{d.ss_method}</span>]);
    }
    if (p === 'anytls') reviewRows.push([t('inb.padding'), st.padding_scheme.filter((x) => x.trim()).length ? t('inb.paddingCustom') : t('inb.paddingDefault')]);
    if (p === 'masque') reviewRows.push([t('inb.pool'), st.pool.join(', ')]);
    if (isWG(p)) {
      reviewRows.push([t('inb.wgAddress'), st.address || t('common.auto')]);
      reviewRows.push([t('inb.dns'), st.dns.join(', ') || '—']);
      reviewRows.push([t('inb.mtu'), String(st.mtu)]);
      if (p === 'amneziawg') reviewRows.push([t('inb.awgParams'), st.awg ? `Jc ${st.awg.jc} · S1 ${st.awg.s1} · S2 ${st.awg.s2}` : t('common.auto')]);
    }
    if (p === 'tun') {
      reviewRows.push([t('inb.tunName'), st.tun_name]);
      reviewRows.push([t('inb.gateway'), st.gateway.join(', ')]);
      reviewRows.push([t('inb.routes'), st.routes.join(', ') || '—']);
    }
    if (p === 'mixed' || p === 'socks') reviewRows.push([t('inb.mixedUdp'), st.udp ? t('common.yes') : t('common.no')]);
    if (p === 'socks') reviewRows.push([t('inb.socksAuth'), st.no_auth ? t('inb.socksNoAuth') : t('inb.socksPassword')]);
    if (p === 'tunnel') reviewRows.push([t('inb.forwardTo'), `${st.target_address}:${st.target_port} · ${st.tunnel_network || 'tcp'}`]);
    if (p === 'mtproto') reviewRows.push([t('inb.fakeTls'), st.faketls_domain || 'www.cloudflare.com']);
    if (sniffingApplies(p)) reviewRows.push([t('inb.sniffing'), d.sniffing ? t('common.yes') : t('common.no')]);
    {
      const adv = cleanAdvanced(d);
      reviewRows.push([t('adv.title'), adv ? Object.keys(adv).map((k) => t(`adv.key.${k}` as MessageKey)).join(lang === 'fa' ? '، ' : ', ') : t('adv.none')]);
    }
  }
  const flowNodes = [
    protoName(p),
    isV2(p) ? d.network : transportLabel(tr) || 'tun',
    isV2(p) ? d.security : tlsRequired(p) || (p === 'http' && d.security === 'tls') ? 'tls' : p === 'shadowtls' ? 'shadowtls' : engineName(engineOf(p)),
  ];

  return (
    <Sheet
      open={open}
      onClose={onClose}
      width={720}
      title={editing ? t('inb.wizard.editTitle') : t('inb.wizard.title')}
      subtitle={<span>{t('inb.stepOf', { n: step + 1, total: steps.length })}</span>}
      footer={
        <>
          {step > 0 && (
            <button className="btn" onClick={back}>
              <BackIcon size={17} />
              {t('common.back')}
            </button>
          )}
          {step < last ? (
            <button className="btn btn--primary" onClick={next}>
              {t('common.next')}
              <NextIcon size={17} />
            </button>
          ) : (
            <button className="btn btn--primary" onClick={submit} disabled={save.isPending}>
              {save.isPending ? <Loader2 size={17} className="spin" /> : <Check size={17} />}
              {save.isPending ? t('common.saving') : editing ? t('common.save') : t('common.create')}
            </button>
          )}
        </>
      }
    >
      <ol className={s.stepper} aria-label={t('inb.wizard.title')}>
        {steps.map((id, i) => (
          <li key={id} className={`${s.step} ${i === step ? s.stepNow : ''} ${i < step ? s.stepDone : ''}`} aria-current={i === step ? 'step' : undefined}>
            <button
              type="button"
              className={s.stepDot}
              disabled={i > step}
              onClick={() => {
                if (i < step) {
                  setDir(-1);
                  setStep(i);
                }
              }}
              aria-label={t(STEP_LABEL[id])}
            >
              {i < step ? <Check size={14} strokeWidth={3} /> : n(i + 1)}
            </button>
            <span className={s.stepLabel}>{t(STEP_LABEL[id])}</span>
          </li>
        ))}
      </ol>

      {/* Step change: a keyed div with a CSS transform-only enter. No exit
          animation and no AnimatePresence "wait": that waited for the old
          step's opacity exit to finish before mounting the next step, and in
          WebViews that never advance animations (Telegram on Android) it never
          finished, leaving the body blank. Content is visible even if the
          animation never runs. */}
        <div key={stepId} className={`${s.stepBody} ${dir > 0 ? s.stepFwd : s.stepBack}`}>
          {stepId === 'protocol' && (
            <div className={s.groups}>
              {PROTOCOL_GROUPS.map((g) => (
                <section key={g.id} className={s.group} aria-labelledby={`pg-${g.id}`}>
                  <header className={s.groupHead}>
                    <h3 id={`pg-${g.id}`}>{t(`inb.group.${g.id}` as MessageKey)}</h3>
                    <span>{t(`inb.group.${g.id}.d` as MessageKey)}</span>
                  </header>
                  <div className={s.protoTiles} role="radiogroup" aria-labelledby={`pg-${g.id}`}>
                    {g.protocols.map((pp) => {
                      const on = d.protocol === pp;
                      const ptr = transportsOf(defaults(pp));
                      const eng = engineOf(pp);
                      return (
                        <button key={pp} type="button" role="radio" aria-checked={on} className={`${s.protoTile} ${on ? s.tileOn : ''}`} onClick={() => pickProtocol(pp)} data-proto={pp}>
                          <span className={s.protoTop}>
                            <ProtoGlyph protocol={pp} size={40} />
                            <span className={s.engineTag} data-engine={eng} title={`${t('inb.engine')}: ${engineName(eng)}`}>
                              {engineName(eng)}
                            </span>
                            <span className={s.protoCheck} aria-hidden="true">
                              {on && <Check size={13} strokeWidth={3} />}
                            </span>
                          </span>
                          <strong className="display">{protoName(pp)}</strong>
                          <span className={s.protoDesc}>{t(`inb.proto.${pp}` as MessageKey)}</span>
                          <span className={s.protoTags}>
                            {transportLabel(ptr) && <i>{transportLabel(ptr)}</i>}
                            {pp === 'tun' && <i>L3</i>}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                  {g.protocols.includes(p) && <LimitsNote protocol={p} />}
                </section>
              ))}
            </div>
          )}

          {stepId === 'connection' && (
            <div className={s.formGrid}>
              <div className={s.span2}>
                <Field label={t('inb.remark')} error={err('remark')}>
                  <input className="input" value={d.remark} onChange={(e) => patch({ remark: e.target.value })} aria-invalid={!!err('remark')} data-autofocus placeholder={`${protoName(p)} · Main`} maxLength={128} />
                </Field>
              </div>

              {(tunnels.length > 0 || !!d.tunnel_id) && hasPort(p) && (
                <div className={s.span2} style={{ display: 'grid', gap: 14 }}>
                  <Field label={t('inb.viaTunnel')} hint={viaTunnel ? t('inb.viaRuns', { exit: viaTunnel.exit_node_id ? viaTunnel.exit_name : t('tun.main'), entry: viaTunnel.entry_node_id ? viaTunnel.entry_name : t('tun.main') }) : t('inb.viaHint')} error={err('tunnel')}>
                    <Select
                      value={d.tunnel_id ?? 0}
                      onChange={(v) => patch({ tunnel_id: v, tunnel_port: v ? d.tunnel_port || 0 : 0 })}
                      ariaLabel={t('inb.viaTunnel')}
                      options={[
                        { value: 0, label: t('inb.viaNone') },
                        ...(tunnelsQ.data ?? [])
                          .filter((x) => tunnels.includes(x) || x.id === d.tunnel_id)
                          .map((x) => ({ value: x.id, label: x.name, hint: `${x.entry_node_id ? x.entry_name : t('tun.main')} → ${x.exit_node_id ? x.exit_name : t('tun.main')}` })),
                      ]}
                    />
                  </Field>
                  {viaTunnel && (
                    <Field label={t('inb.tunnelPort')} hint={t('inb.tunnelPortHint')} error={err('tunnel_port')}>
                      <input
                        className="input ltr"
                        dir="ltr"
                        inputMode="numeric"
                        value={d.tunnel_port ? String(d.tunnel_port) : ''}
                        placeholder={d.port ? String(d.port) : ''}
                        onChange={(e) => {
                          const v = e.target.value.replace(/[۰-۹]/g, (c) => String(c.charCodeAt(0) - 0x6f0)).replace(/\D/g, '');
                          patch({ tunnel_port: v ? Number(v) : 0 });
                        }}
                        aria-invalid={!!err('tunnel_port')}
                      />
                    </Field>
                  )}
                  {viaTunnel && hasUsers(p) && (
                    <p className={s.note} role="note" data-real-ip={tunnelRealIP || 'on'}>
                      {tunnelRealIP ? t(`inb.realIP.${tunnelRealIP}`, { names: (viaTunnel.real_ip?.needs_update ?? []).join(lang === 'fa' ? '، ' : ', ') }) : t('inb.realIP.on')}
                    </p>
                  )}
                </div>
              )}

              {!viaTunnel && nodes.length > 0 && nodeCapable(p) && (
                <div className={s.span2}>
                  <span className="field__label">{t('inb.runsOn')}</span>
                  <div className="seg" role="radiogroup" aria-label={t('inb.runsOn')}>
                    <button type="button" role="radio" aria-checked={!onNodes} onClick={() => setOnNodes(false)}>
                      {t('inb.runMain')}
                    </button>
                    <button
                      type="button"
                      role="radio"
                      aria-checked={onNodes}
                      onClick={() => {
                        setOnNodes(true);
                        // A fresh choice of nodes runs on the nodes only.
                        if (!legacyBoth) patch({ serve_main: false });
                      }}
                    >
                      {t('inb.runNodes')}
                    </button>
                  </div>
                  {onNodes ? (
                    <>
                      <div className={s.nodePick} role="group" aria-label={t('inb.runNodes')}>
                        {nodes.map((nd) => {
                          const on = d.node_ids.includes(nd.id);
                          // An agent too old for this protocol cannot take it (one it already runs stays listed).
                          const old = nodeTooOld(p, nd.state) && !(editing?.protocol === p && editing.node_ids?.includes(nd.id));
                          return (
                            <button
                              key={nd.id}
                              type="button"
                              role="checkbox"
                              aria-checked={on}
                              disabled={old && !on}
                              title={old ? t('inb.nodeOldHint') : undefined}
                              className={`${s.nodeOpt} ${on ? s.nodeOn : ''}`}
                              onClick={() => patch({ node_ids: on ? d.node_ids.filter((x) => x !== nd.id) : [...d.node_ids, nd.id] })}
                            >
                              <span className={s.nodeCheck}>{on && <Check size={13} strokeWidth={3} />}</span>
                              <span className={s.nodeText}>
                                <strong>{nd.name}</strong>
                                <small className="ltr">{nd.address}</small>
                              </span>
                              {!nd.enabled && <span className="chip chip--disabled">{t('inb.nodeOff')}</span>}
                              {old && <span className="chip chip--disabled">{t('inb.nodeOld')}</span>}
                            </button>
                          );
                        })}
                      </div>
                      {err('nodes') && <span className="field__error">{err('nodes')}</span>}
                      {legacyBoth ? (
                        <div className={s.switchLine}>
                          <span>
                            {t('inb.alsoMain')}
                            <small className="field__hint" style={{ display: 'block' }}>
                              {t('inb.alsoMainHint')}
                            </small>
                          </span>
                          <Switch checked={d.serve_main} onChange={(v) => patch({ serve_main: v })} label={t('inb.alsoMain')} />
                        </div>
                      ) : (
                        <p className={s.infoNote}>{t('inb.nodesOnlyNote')}</p>
                      )}
                    </>
                  ) : (
                    <span className="field__hint">{t('inb.runsOnHint')}</span>
                  )}
                </div>
              )}

              {isV2(p) && (
                <div className={s.span2}>
                  <span className="field__label">{t('inb.step.transport')}</span>
                  <div className={`${s.tiles} ${s.tilesSm}`} role="radiogroup" aria-label={t('inb.step.transport')}>
                    {networksOf(p).map((net) => {
                      const disabled = false;
                      return (
                        <button key={net} type="button" role="radio" aria-checked={d.network === net} disabled={disabled} className={`${s.tile} ${s.tileSm} ${d.network === net ? s.tileOn : ''}`} onClick={() => setNetwork(net)}>
                          <strong className="mono">{net}</strong>
                          <span>{t(`inb.net.${net}` as MessageKey)}</span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {hasPort(p) ? (
                <>
                  <Field label={portLabel} error={err('port')}>
                    <span className={s.portField}>
                      <input className="input num ltr" type="number" inputMode="numeric" min={1} max={65535} value={d.port || ''} placeholder={portHint(p) ? t('inb.portPlaceholder', { port: portHint(p) }) : undefined} aria-required onChange={(e) => patch({ port: e.target.value === '' ? 0 : Number(e.target.value) })} aria-invalid={!!err('port')} />
                      {transportLabel(tr) && <span className={s.portTag}>{transportLabel(tr)}</span>}
                    </span>
                  </Field>
                  <Field label={t('inb.listen')} hint={t('inb.listenHint')} error={err('listen')} optional>
                    <input className="input ltr" value={d.listen} onChange={(e) => patch({ listen: e.target.value })} placeholder="0.0.0.0" aria-invalid={!!err('listen')} />
                  </Field>
                  <PortCheck draft={d} inboundId={editing?.id} />
                </>
              ) : (
                <p className={`${s.span2} ${s.infoNote}`}>{t('inb.noPortTun')}</p>
              )}

              {isV2(p) && (d.network === 'ws' || d.network === 'httpupgrade' || d.network === 'xhttp') && (
                <>
                  <Field label={t('inb.path')}>
                    <input className="input ltr mono" value={d.transport.path} onChange={(e) => patchT({ path: e.target.value })} />
                  </Field>
                  <Field label={t('inb.host')} optional>
                    <input className="input ltr" value={d.transport.host} onChange={(e) => patchT({ host: e.target.value })} />
                  </Field>
                </>
              )}
              {isV2(p) && d.network === 'grpc' && (
                <>
                  <Field label={t('inb.serviceName')}>
                    <input className="input ltr mono" value={d.transport.service_name} onChange={(e) => patchT({ service_name: e.target.value })} />
                  </Field>
                  <Field label={t('inb.mode')}>
                    <Select<string> ltr mono value={d.transport.mode || 'gun'} onChange={(v) => patchT({ mode: v })} ariaLabel={t('inb.mode')} options={GRPC_MODES.map((m) => ({ value: m, label: m }))} />
                  </Field>
                </>
              )}
              {isV2(p) && d.network === 'xhttp' && (
                <Field label={t('inb.mode')}>
                  <Select<string>
                    ltr
                    mono
                    value={d.transport.mode || 'auto'}
                    onChange={(v) => patchT({ mode: v })}
                    ariaLabel={t('inb.mode')}
                    options={XHTTP_MODES.map((m) => ({ value: m, label: m }))}
                  />
                </Field>
              )}
              {p === 'shadowsocks' && (
                <Field label={t('inb.ssMethod')}>
                  <Select<string> ltr mono value={d.ss_method} onChange={(v) => patch({ ss_method: v })} ariaLabel={t('inb.ssMethod')} options={SS_METHODS.map((m) => ({ value: m, label: m }))} />
                </Field>
              )}

              {(p === 'hysteria' || p === 'hysteria1') && (
                <>
                  <div className={s.span2}>
                    <Field label={t('inb.obfsPassword')} hint={t(p === 'hysteria1' ? 'inb.hy1ObfsHint' : 'inb.obfsHint')} optional>
                      <input className="input ltr mono" value={d.settings.obfs_password} onChange={(e) => patchS({ obfs_password: e.target.value })} autoComplete="off" spellCheck={false} />
                    </Field>
                  </div>
                  <Field label={t('inb.upMbps')} hint={t(p === 'hysteria1' ? 'inb.hy1MbpsHint' : 'inb.mbpsHint')} error={err('up')}>
                    <NumInput value={d.settings.up_mbps} onChange={(v) => patchS({ up_mbps: v })} min={p === 'hysteria1' ? 1 : 0} max={100000} invalid={!!err('up')} />
                  </Field>
                  <Field label={t('inb.downMbps')} hint={t(p === 'hysteria1' ? 'inb.hy1MbpsHint' : 'inb.mbpsHint')} error={err('down')}>
                    <NumInput value={d.settings.down_mbps} onChange={(v) => patchS({ down_mbps: v })} min={p === 'hysteria1' ? 1 : 0} max={100000} invalid={!!err('down')} />
                  </Field>
                </>
              )}
              {p === 'hysteria' && (
                <>
                  <div className={s.span2}>
                    <Field label={t('inb.hopPorts')} hint={t('inb.hopHint')} error={err('hop')} optional>
                      <input
                        className="input ltr mono"
                        value={d.settings.hop_ports}
                        onChange={(e) => patchS({ hop_ports: e.target.value })}
                        placeholder="20000-30000"
                        inputMode="numeric"
                        autoComplete="off"
                        spellCheck={false}
                        aria-invalid={!!err('hop')}
                        data-field="hop_ports"
                      />
                    </Field>
                  </div>
                  {!!d.settings.hop_ports.trim() && (
                    <>
                      <Field label={t('inb.hopInterval')} hint={t('inb.hopIntervalHint')} error={err('hopInterval')}>
                        <NumInput value={d.settings.hop_interval} onChange={(v) => patchS({ hop_interval: v })} min={0} max={3600} invalid={!!err('hopInterval')} />
                      </Field>
                      <p className={`${s.span2} ${s.infoNote}`}>{t('inb.hopNote')}</p>
                    </>
                  )}
                </>
              )}
              {p === 'shadowtls' && (
                <>
                  <div className={s.span2}>
                    <Field label={t('inb.handshake')} hint={t('inb.handshakeHint')} error={err('handshake')}>
                      <input
                        className="input ltr"
                        value={d.settings.handshake_server}
                        onChange={(e) => patchS({ handshake_server: e.target.value })}
                        placeholder="www.microsoft.com"
                        autoComplete="off"
                        spellCheck={false}
                        aria-invalid={!!err('handshake')}
                      />
                    </Field>
                  </div>
                  <Field label={t('inb.handshakePort')} error={err('handshakePort')}>
                    <NumInput value={d.settings.handshake_port} onChange={(v) => patchS({ handshake_port: v })} min={1} max={65535} invalid={!!err('handshakePort')} />
                  </Field>
                  <Field label={t('inb.stlsInner')}>
                    <Select<string> ltr mono value={d.ss_method || STLS_METHODS[0]} onChange={(v) => patch({ ss_method: v })} ariaLabel={t('inb.stlsInner')} options={STLS_METHODS.map((m) => ({ value: m, label: m }))} />
                  </Field>
                  <p className={`${s.span2} ${s.infoNote}`}>{t('inb.stlsNote')}</p>
                </>
              )}
              {p === 'anytls' && (
                <div className={s.span2}>
                  <Field label={t('inb.padding')} hint={t('inb.paddingHint')} error={err('padding')} optional>
                    <textarea
                      className="input ltr mono"
                      rows={4}
                      value={d.settings.padding_scheme.join('\n')}
                      onChange={(e) => patchS({ padding_scheme: e.target.value.split('\n') })}
                      placeholder={ANYTLS_PADDING.slice(0, 3).join('\n')}
                      spellCheck={false}
                      aria-invalid={!!err('padding')}
                    />
                  </Field>
                  <div className={s.chipRow}>
                    <button type="button" className="pill" onClick={() => patchS({ padding_scheme: [...ANYTLS_PADDING] })}>
                      {t('inb.paddingFill')}
                    </button>
                    <button type="button" className="pill" onClick={() => patchS({ padding_scheme: [] })}>
                      {t('inb.paddingDefault')}
                    </button>
                  </div>
                </div>
              )}
              {p === 'shadowquic' && (
                <>
                  <div className={s.span2}>
                    <Field label={t('inb.sqHandshake')} hint={t('inb.sqHandshakeHint')} error={err('handshake')}>
                      <input
                        className="input ltr"
                        value={d.settings.handshake_server}
                        onChange={(e) => patchS({ handshake_server: e.target.value })}
                        placeholder="www.cloudflare.com"
                        autoComplete="off"
                        spellCheck={false}
                        aria-invalid={!!err('handshake')}
                      />
                    </Field>
                  </div>
                  <Field label={t('inb.handshakePort')} error={err('handshakePort')}>
                    <NumInput value={d.settings.handshake_port} onChange={(v) => patchS({ handshake_port: v })} min={1} max={65535} invalid={!!err('handshakePort')} />
                  </Field>
                  <Field label={t('inb.congestion')}>
                    <Select<string>
                      ltr
                      mono
                      value={d.settings.congestion || 'bbr'}
                      onChange={(v) => patchS({ congestion: v as InboundSettings['congestion'] })}
                      ariaLabel={t('inb.congestion')}
                      options={TUIC_CONGESTIONS.map((m) => ({ value: m, label: m }))}
                    />
                  </Field>
                  <p className={`${s.span2} ${s.infoNote}`}>{t('inb.sqNote')}</p>
                </>
              )}
              {p === 'mieru' && (
                <>
                  <Field label={t('inb.mieruMux')} hint={t('inb.mieruMuxHint')}>
                    <Select<string>
                      ltr
                      mono
                      value={d.settings.multiplexing || 'MULTIPLEXING_LOW'}
                      onChange={(v) => patchS({ multiplexing: v })}
                      ariaLabel={t('inb.mieruMux')}
                      options={MIERU_MUX.map((m) => ({ value: m, label: m.replace('MULTIPLEXING_', '').toLowerCase() }))}
                    />
                  </Field>
                  <p className={`${s.span2} ${s.infoNote}`}>{t('inb.mieruNote')}</p>
                </>
              )}
              {p === 'trusttunnel' && (
                <>
                  <Field label={t('inb.ttUpstream')} hint={t('inb.ttUpstreamHint')}>
                    <Select<string>
                      value={d.settings.upstream || 'both'}
                      onChange={(v) => patchS({ upstream: v as InboundSettings['upstream'] })}
                      ariaLabel={t('inb.ttUpstream')}
                      options={TT_UPSTREAMS.map((m) => ({ value: m, label: t(`inb.tt.${m}` as MessageKey) }))}
                    />
                  </Field>
                  <p className={`${s.span2} ${s.infoNote}`}>{t('inb.ttNote')}</p>
                </>
              )}
              {isDnsTunnel(p) && (
                <>
                  <div className={s.span2}>
                    <Field label={t('dns.domain')} hint={t('dns.domainHint')} error={err('dnsDomain')}>
                      <input
                        className="input ltr"
                        value={d.settings.domain ?? ''}
                        onChange={(e) => patchS({ domain: e.target.value.trim() })}
                        placeholder="t.example.com"
                        autoComplete="off"
                        spellCheck={false}
                        aria-invalid={!!err('dnsDomain')}
                      />
                    </Field>
                    {dnsSuggest && dnsSuggest.domain !== (d.settings.domain ?? '').trim().toLowerCase().replace(/\.$/, '') && (
                      <button type="button" className="btn btn--sm btn--ghost ltr" onClick={() => patchS({ domain: dnsSuggest.domain, ns_host: dnsSuggest.ns })}>
                        <Sparkles size={14} /> {t('dns.useSuggest', { domain: dnsSuggest.domain })}
                      </button>
                    )}
                  </div>
                  <div className={s.span2}>
                    <Field label={t('dns.nsHost')} hint={t('dns.nsHostHint')} error={err('nsHost')} optional>
                      <input
                        className="input ltr"
                        value={d.settings.ns_host ?? ''}
                        onChange={(e) => patchS({ ns_host: e.target.value.trim() })}
                        placeholder={suggestNsHost(d.settings.domain ?? '') || 'ns.example.com'}
                        autoComplete="off"
                        spellCheck={false}
                        aria-invalid={!!err('nsHost')}
                      />
                    </Field>
                  </div>
                  {dnsKeys(p) && (
                    <div className={s.span2}>
                      <Field label={t('dns.key')} hint={editing?.settings?.public_key ? t('dns.keyEditHint') : t('dns.keyHint')} error={err('dnsKey')} optional>
                        <input
                          className={`input ltr${d.settings.private_key ? ' mono' : ''}`}
                          value={d.settings.private_key ?? ''}
                          onChange={(e) => patchS({ private_key: e.target.value.trim() })}
                          placeholder={t('dns.keyAuto')}
                          autoComplete="off"
                          spellCheck={false}
                          aria-invalid={!!err('dnsKey')}
                        />
                      </Field>
                      {!!d.settings.public_key && d.settings.private_key === editing?.settings?.private_key && (
                        <p className={s.infoNote}>
                          <KeyRound size={15} aria-hidden="true" />
                          <span>
                            {t('inb.publicKey')}: <span className="ltr mono">{d.settings.public_key}</span>
                          </span>
                        </p>
                      )}
                    </div>
                  )}
                  {dnsKeys(p) && (
                    <Field label={t('dns.mtu')} hint={t('dns.mtuHint')} error={err('dnsMtu')}>
                      <NumInput value={d.settings.mtu} onChange={(v) => patchS({ mtu: v })} min={256} max={4096} invalid={!!err('dnsMtu')} />
                    </Field>
                  )}
                  {p === 'vaydns' && (
                    <Field label={t('dns.recordType')} hint={t('dns.recordTypeHint')}>
                      <Select<string>
                        ltr
                        mono
                        value={d.settings.record_type || 'txt'}
                        onChange={(v) => patchS({ record_type: v })}
                        ariaLabel={t('dns.recordType')}
                        options={VAYDNS_RECORDS.map((m) => ({ value: m, label: m.toUpperCase() }))}
                      />
                    </Field>
                  )}
                  <div className={s.span2}>
                    <Field label={t('dns.resolvers')} hint={t('dns.resolversHint')} error={err('resolvers')}>
                      <CsvInput value={d.settings.resolvers ?? []} onChange={(v) => patchS({ resolvers: v })} placeholder="8.8.8.8:53, 1.1.1.1:53" invalid={!!err('resolvers')} />
                    </Field>
                  </div>
                  <p className={`${s.span2} ${s.infoNote}`}>{t(`dns.note.${p}` as MessageKey)}</p>
                </>
              )}
              {mainOnly(p) && nodes.length > 0 && <p className={`${s.span2} ${s.infoNote}`}>{t('inb.engineMainOnly', { engine: engineName(engineOf(p)) })}</p>}
              {p === 'tuic' && (
                <Field label={t('inb.congestion')}>
                  <Select<string>
                    ltr
                    mono
                    value={d.settings.congestion || 'bbr'}
                    onChange={(v) => patchS({ congestion: v as InboundSettings['congestion'] })}
                    ariaLabel={t('inb.congestion')}
                    options={TUIC_CONGESTIONS.map((m) => ({ value: m, label: m }))}
                  />
                </Field>
              )}
              {p === 'masque' && (
                <>
                  <div className={s.span2}>
                    <Field label={t('inb.pool')} hint={t('inb.poolHint')} error={err('pool')}>
                      <CsvInput value={d.settings.pool} onChange={(v) => patchS({ pool: v })} placeholder="10.14.0.1/24, fd14::1/64" invalid={!!err('pool')} />
                    </Field>
                  </div>
                  <Field label={t('inb.mtu')} error={err('mtu')}>
                    <NumInput value={d.settings.mtu} onChange={(v) => patchS({ mtu: v })} min={1280} max={65535} invalid={!!err('mtu')} />
                  </Field>
                  <Field label={t('inb.masquePath')} error={err('path')}>
                    <input className="input ltr mono" value={d.settings.path} onChange={(e) => patchS({ path: e.target.value })} placeholder={MASQUE_PATH} />
                  </Field>
                </>
              )}
              {isWG(p) && (
                <>
                  <Field label={t('inb.wgAddress')} hint={t('inb.wgAddressHint')} error={err('address')}>
                    <input className="input ltr mono" value={d.settings.address} onChange={(e) => patchS({ address: e.target.value })} placeholder="10.66.66.1/24" aria-invalid={!!err('address')} />
                  </Field>
                  <Field label={t('inb.dns')} hint={t('inb.dnsHint')} error={err('dns')}>
                    <CsvInput value={d.settings.dns} onChange={(v) => patchS({ dns: v })} placeholder="1.1.1.1, 8.8.8.8" invalid={!!err('dns')} />
                  </Field>
                  <Field label={t('inb.mtu')} error={err('mtu')}>
                    <NumInput value={d.settings.mtu} onChange={(v) => patchS({ mtu: v })} min={1280} max={1500} invalid={!!err('mtu')} />
                  </Field>
                  <Field label={t('inb.keepalive')} hint={t('inb.keepaliveHint')} error={err('keepalive')}>
                    <NumInput value={d.settings.keepalive} onChange={(v) => patchS({ keepalive: v })} min={0} max={600} invalid={!!err('keepalive')} />
                  </Field>
                </>
              )}
              {p === 'tun' && (
                <>
                  <Field label={t('inb.tunName')} hint={t('inb.tunNameHint')} error={err('tunName')}>
                    <input className="input ltr mono" value={d.settings.tun_name} onChange={(e) => patchS({ tun_name: e.target.value })} maxLength={15} aria-invalid={!!err('tunName')} />
                  </Field>
                  <Field label={t('inb.mtu')} error={err('mtu')}>
                    <NumInput value={d.settings.mtu} onChange={(v) => patchS({ mtu: v })} min={576} max={9000} invalid={!!err('mtu')} />
                  </Field>
                  <div className={s.span2}>
                    <Field label={t('inb.gateway')} hint={t('inb.gatewayHint')} error={err('gateway')}>
                      <CsvInput value={d.settings.gateway} onChange={(v) => patchS({ gateway: v })} placeholder="10.77.0.1/24" invalid={!!err('gateway')} />
                    </Field>
                  </div>
                  <div className={s.span2}>
                    <Field label={t('inb.routes')} hint={t('inb.routesHint')} error={err('routes')} optional>
                      <CsvInput value={d.settings.routes} onChange={(v) => patchS({ routes: v })} placeholder="10.10.0.0/16, 192.168.50.0/24" invalid={!!err('routes')} />
                    </Field>
                  </div>
                </>
              )}
              {(p === 'mixed' || p === 'socks') && (
                <div className={`${s.span2} ${s.switchLine}`}>
                  <span>{t('inb.mixedUdp')}</span>
                  <Switch checked={d.settings.udp} onChange={(v) => patchS({ udp: v })} label={t('inb.mixedUdp')} />
                </div>
              )}
              {p === 'socks' && (
                <>
                  <div className={`${s.span2} ${s.switchLine}`}>
                    <span>{t('inb.socksAuthOn')}</span>
                    <Switch checked={!d.settings.no_auth} onChange={(v) => patchS({ no_auth: !v })} label={t('inb.socksAuthOn')} />
                  </div>
                  {d.settings.no_auth ? (
                    <p className={`${s.span2} ${s.warnNote}`}>
                      <AlertTriangle size={16} aria-hidden="true" />
                      <span>{t('inb.socksNoAuthWarn')}</span>
                    </p>
                  ) : (
                    <p className={`${s.span2} ${s.note}`}>{t('inb.socksAuthHint')}</p>
                  )}
                </>
              )}
              {p === 'tunnel' && (
                <>
                  <Field label={t('inb.targetAddress')} error={err('target')}>
                    <input className="input ltr" value={d.settings.target_address} onChange={(e) => patchS({ target_address: e.target.value })} placeholder="127.0.0.1" aria-invalid={!!err('target')} />
                  </Field>
                  <Field label={t('inb.targetPort')} error={err('targetPort')}>
                    <NumInput value={d.settings.target_port} onChange={(v) => patchS({ target_port: v })} min={1} max={65535} placeholder="22" invalid={!!err('targetPort')} />
                  </Field>
                  <Field label={t('inb.tunnelNetwork')}>
                    <Select<string>
                      ltr
                      mono
                      value={d.settings.tunnel_network || 'tcp'}
                      onChange={(v) => patchS({ tunnel_network: v as InboundSettings['tunnel_network'] })}
                      ariaLabel={t('inb.tunnelNetwork')}
                      options={[
                        { value: 'tcp', label: 'TCP' },
                        { value: 'udp', label: 'UDP' },
                        { value: 'tcp,udp', label: 'TCP + UDP' },
                      ]}
                    />
                  </Field>
                </>
              )}
              {p === 'mtproto' && (
                <div className={s.span2}>
                  <Field label={t('inb.fakeTls')} hint={t('inb.fakeTlsHint')} error={err('faketls')}>
                    <input className="input ltr" value={d.settings.faketls_domain} onChange={(e) => patchS({ faketls_domain: e.target.value })} placeholder="www.cloudflare.com" aria-invalid={!!err('faketls')} />
                  </Field>
                </div>
              )}

              {hasUsers(p) && (
                <div className={s.span2}>
                  <Field label={t('inb.addressOverride')} hint={t('inb.addressOverrideHint')} optional>
                    <input className="input ltr" value={d.address_override} onChange={(e) => patch({ address_override: e.target.value })} />
                  </Field>
                </div>
              )}
              {!hasUsers(p) && <p className={`${s.span2} ${s.note}`}>{t('inb.noLinksNote')}</p>}
              {sniffingApplies(p) && (
                <div className={`${s.span2} ${s.switchLine}`}>
                  <span>{t('inb.sniffing')}</span>
                  <Switch checked={d.sniffing} onChange={(v) => patch({ sniffing: v })} label={t('inb.sniffing')} />
                </div>
              )}
              <ConnectionAdvanced d={d} setAdv={setAdv} err={err} inbounds={allInbounds.data ?? []} editing={editing} />
              {needsNetAdmin(p) && (
                <p className={`${s.span2} ${s.warnNote}`}>
                  <AlertTriangle size={16} aria-hidden="true" />
                  <span>{t('inb.netAdminNote')}</span>
                </p>
              )}
            </div>
          )}

          {stepId === 'security' && isV2(p) && (
            <div className={s.formGrid}>
              <div className={s.span2}>
                <div className={`${s.tiles} ${s.tilesSec}`} role="radiogroup" aria-label={t('inb.step.security')}>
                  {SECURITIES.map((sec) => {
                    const disabled = !securitiesOf(p, d.network).includes(sec);
                    const Icon = sec === 'none' ? ShieldOff : sec === 'tls' ? Lock : Sparkles;
                    return (
                      <button key={sec} type="button" role="radio" aria-checked={d.security === sec} disabled={disabled} className={`${s.tile} ${s.tileSm} ${d.security === sec ? s.tileOn : ''}`} onClick={() => setSecurity(sec)}>
                        <Icon size={22} />
                        <strong className="display">{sec === 'none' ? t('common.none') : sec === 'tls' ? 'TLS' : 'Reality'}</strong>
                        <span>{t(`inb.sec.${sec}`)}</span>
                      </button>
                    );
                  })}
                </div>
                {!realityAllowed(d) && <p className={s.note}>{t('inb.realityOnly')}</p>}
              </div>

              {d.security === 'tls' && d.tls && (
                <>
                  {certButtons}
                  <Field label={t('inb.sni')}>
                    <input className="input ltr" value={d.tls.sni} onChange={(e) => patchTls({ sni: e.target.value })} />
                  </Field>
                  <Field label={t('inb.fingerprint')}>
                    <Select<string> ltr mono value={d.tls.fingerprint || 'chrome'} onChange={(v) => patchTls({ fingerprint: v })} ariaLabel={t('inb.fingerprint')} options={FPS.map((f) => ({ value: f, label: f }))} />
                  </Field>
                  <div className={s.span2}>
                    <span className="field__label">{t('inb.alpn')}</span>
                    <div className={s.chipRow}>
                      {ALPNS.map((a) => {
                        const on = d.tls!.alpn.includes(a);
                        return (
                          <button key={a} type="button" className="pill mono" aria-pressed={on} onClick={() => patchTls({ alpn: on ? d.tls!.alpn.filter((x) => x !== a) : [...d.tls!.alpn, a] })}>
                            {a}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                  <div className={`${s.span2} ${s.switchLine}`}>
                    <span>{t('inb.allowInsecure')}</span>
                    <Switch checked={d.tls.allow_insecure} onChange={(v) => patchTls({ allow_insecure: v })} label={t('inb.allowInsecure')} />
                  </div>
                </>
              )}

              {d.security === 'reality' && d.reality && (
                <>
                  <Field label={t('inb.dest')} error={err('dest')}>
                    <input className="input ltr" value={d.reality.dest} onChange={(e) => patchReality({ dest: e.target.value })} />
                  </Field>
                  <Field label={t('inb.serverNames')} hint={t('inb.serverNamesHint')} error={err('serverNames')}>
                    <CsvInput value={d.reality.server_names} onChange={(v) => patchReality({ server_names: v })} invalid={!!err('serverNames')} />
                  </Field>
                  <div className={`${s.span2} ${s.keyBox}`}>
                    <div className={s.keyHead}>
                      <span className="field__label">
                        <KeyRound size={15} /> {t('inb.privateKey')} / {t('inb.publicKey')}
                      </span>
                      <button type="button" className="btn btn--sm btn--primary" onClick={genReality} disabled={genBusy}>
                        {genBusy ? <Loader2 size={15} className="spin" /> : <Sparkles size={15} />}
                        {t('inb.genKeys')}
                      </button>
                    </div>
                    <div className={s.keys}>
                      <label>
                        <small>{t('inb.privateKey')}</small>
                        <code className="mono ltr">{d.reality.private_key || '—'}</code>
                      </label>
                      <label>
                        <small>{t('inb.publicKey')}</small>
                        <code className="mono ltr">{d.reality.public_key || '—'}</code>
                      </label>
                      <label>
                        <small>{t('inb.shortIds')}</small>
                        <code className="mono ltr">{d.reality.short_ids.join(', ') || '—'}</code>
                      </label>
                    </div>
                    {!d.reality.private_key && <span className="field__hint">{t('inb.keysAuto')}</span>}
                  </div>
                  <Field label={t('inb.fingerprint')}>
                    <Select<string> ltr mono value={REALITY_FPS.includes(d.reality.fingerprint) ? d.reality.fingerprint : 'chrome'} onChange={(v) => patchReality({ fingerprint: v })} ariaLabel={t('inb.fingerprint')} options={REALITY_FPS.map((f) => ({ value: f, label: f }))} />
                  </Field>
                  <Field label={t('inb.spiderX')}>
                    <input className="input ltr mono" value={d.reality.spider_x} onChange={(e) => patchReality({ spider_x: e.target.value })} />
                  </Field>
                </>
              )}

              {enc && (
                <div className={`${s.span2} ${s.keyBox}`} data-section="vless-encryption">
                  <div className={s.encHead}>
                    <span>
                      <span className={s.encTitle}>
                        <KeyRound size={15} /> {t('inb.enc.title')}
                      </span>
                      <small className="field__hint" style={{ display: 'block' }}>
                        {t('inb.enc.hint')}
                      </small>
                    </span>
                    <Switch checked={enc.enabled} onChange={setEncOn} label={t('inb.enc.title')} />
                  </div>
                  {enc.enabled && (
                    <>
                      <div>
                        <span className="field__label">{t('inb.enc.auth')}</span>
                        <div className="seg" role="radiogroup" aria-label={t('inb.enc.auth')}>
                          {(['x25519', 'mlkem768'] as const).map((a) => (
                            <button
                              key={a}
                              type="button"
                              role="radio"
                              aria-checked={enc.auth === a}
                              onClick={() => {
                                if (enc.auth === a) return;
                                patchEnc({ auth: a, private_key: '', public_key: '' });
                                void genEnc(a, true);
                              }}
                            >
                              <span className="ltr">{a === 'x25519' ? 'X25519' : 'ML-KEM-768'}</span>
                            </button>
                          ))}
                        </div>
                        <span className={`field__hint ${s.encHint}`}>{t(enc.auth === 'mlkem768' ? 'inb.enc.authPq' : 'inb.enc.authX')}</span>
                      </div>
                      <Field label={t('inb.enc.mode')} hint={t(`inb.enc.mode.${enc.mode}` as MessageKey)}>
                        <Select<string>
                          ltr
                          mono
                          value={enc.mode}
                          onChange={(v) => patchEnc({ mode: v as VlessEnc['mode'] })}
                          ariaLabel={t('inb.enc.mode')}
                          options={['native', 'xorpub', 'random'].map((m) => ({ value: m, label: m }))}
                        />
                      </Field>
                      <div>
                        <span className="field__label">{t('inb.enc.rtt')}</span>
                        <div className="seg" role="radiogroup" aria-label={t('inb.enc.rtt')}>
                          {(['0rtt', '1rtt'] as const).map((r) => (
                            <button key={r} type="button" role="radio" aria-checked={enc.rtt === r} onClick={() => patchEnc({ rtt: r, ticket_seconds: r === '0rtt' ? enc.ticket_seconds || 600 : 0 })}>
                              <span className="ltr">{r === '0rtt' ? '0-RTT' : '1-RTT'}</span>
                            </button>
                          ))}
                        </div>
                        <span className={`field__hint ${s.encHint}`}>{t(enc.rtt === '0rtt' ? 'inb.enc.rtt0' : 'inb.enc.rtt1')}</span>
                      </div>
                      {enc.rtt === '0rtt' && (
                        <Field label={t('inb.enc.ticket')} hint={t('inb.enc.ticketHint')} error={err('ticket')}>
                          <NumInput value={enc.ticket_seconds} onChange={(v) => patchEnc({ ticket_seconds: v })} min={1} max={86400} invalid={!!err('ticket')} />
                        </Field>
                      )}
                      <div className={s.keyHead}>
                        <span className="field__label">{t('inb.enc.keys')}</span>
                        <button type="button" className="btn btn--sm btn--primary" onClick={() => genEnc(enc.auth)} disabled={genBusy}>
                          {genBusy ? <Loader2 size={15} className="spin" /> : <Sparkles size={15} />}
                          {t('inb.genKeys')}
                        </button>
                      </div>
                      <div className={s.keys}>
                        <label>
                          <small>{t('inb.enc.serverKey')}</small>
                          <input
                            className="input ltr mono"
                            value={enc.private_key}
                            onChange={(e) => patchEnc({ private_key: e.target.value.trim(), public_key: '' })}
                            placeholder={t('common.auto')}
                            spellCheck={false}
                            autoComplete="off"
                            autoCapitalize="none"
                          />
                        </label>
                        <label>
                          <small>{t('inb.enc.clientKey')}</small>
                          <code className="mono ltr">
                            <span className={s.keyClip}>{enc.public_key || '—'}</span>
                          </code>
                        </label>
                        {enc.public_key && (
                          <span className={s.keyBtns}>
                            <CopyButton text={enc.public_key} label={t('inb.enc.copyClient')} />
                          </span>
                        )}
                      </div>
                      <span className="field__hint">{t('inb.enc.keysHint')}</span>
                      <p className={s.note}>{t('inb.enc.clients')}</p>
                    </>
                  )}
                </div>
              )}

              {flowAllowed && (
                <Field label={t('inb.flow')} hint={enc?.enabled ? t('inb.enc.flowHint') : undefined}>
                  <Select<string>
                    ltr
                    mono
                    value={d.flow}
                    onChange={(v) => patch({ flow: v as InboundInput['flow'] })}
                    ariaLabel={t('inb.flow')}
                    options={[
                      { value: '', label: 'none' },
                      { value: 'xtls-rprx-vision', label: 'xtls-rprx-vision' },
                    ]}
                  />
                </Field>
              )}
              <SecurityAdvanced d={d} setAdv={setAdv} err={err} />
            </div>
          )}

          {stepId === 'security' && p === 'http' && (
            <div className={s.formGrid}>
              <div className={s.span2}>
                <div className={`${s.tiles} ${s.tilesSec2}`} role="radiogroup" aria-label={t('inb.step.security')}>
                  {(['none', 'tls'] as Security[]).map((sec) => {
                    const Icon = sec === 'none' ? ShieldOff : Lock;
                    return (
                      <button key={sec} type="button" role="radio" aria-checked={d.security === sec} className={`${s.tile} ${s.tileSm} ${d.security === sec ? s.tileOn : ''}`} onClick={() => setSecurity(sec)}>
                        <Icon size={22} />
                        <strong className="display">{sec === 'none' ? 'HTTP' : 'HTTPS'}</strong>
                        <span>{t(`inb.sec.${sec}`)}</span>
                      </button>
                    );
                  })}
                </div>
                <p className={s.note}>{t('inb.httpSec')}</p>
              </div>
              {d.security === 'tls' && d.tls && (
                <>
                  {certButtons}
                  <div className={s.span2}>
                    <Field label={t('inb.sni')} optional>
                      <input className="input ltr" value={d.tls.sni} onChange={(e) => patchTls({ sni: e.target.value })} />
                    </Field>
                  </div>
                </>
              )}
            </div>
          )}

          {stepId === 'security' && tlsRequired(p) && (
            <div className={s.formGrid}>
              <p className={`${s.span2} ${s.infoNote}`}>
                <ShieldCheck size={16} aria-hidden="true" />
                <span>{t(p === 'naive' ? 'inb.naiveTlsNote' : p === 'anytls' ? 'inb.anytlsTlsNote' : p === 'hysteria1' ? 'inb.hy1TlsNote' : p === 'trusttunnel' ? 'inb.ttTlsNote' : 'inb.quicTlsNote')}</span>
              </p>
              <div className={s.span2}>
                <Field label={t('inb.quicCert')} hint={p === 'naive' ? t('inb.naiveCertHint') : p === 'trusttunnel' ? t('inb.ttCertHint') : t('inb.quicCertHint')} error={err('cert')}>
                  <Select<number>
                    value={d.tls?.cert_id ?? 0}
                    onChange={(v) => {
                      const c = certs.data?.find((x) => x.id === v);
                      patchTls({ cert_id: v || null, sni: c ? d.tls?.sni || c.domain : d.tls?.sni ?? '', allow_insecure: v ? d.tls?.allow_insecure ?? false : false });
                    }}
                    ariaLabel={t('inb.quicCert')}
                    options={[
                      ...(p === 'naive' ? [] : [{ value: 0, label: t('inb.selfSignedAuto') }]),
                      ...(certs.data ?? [])
                        .filter((c) => p !== 'naive' || c.source !== 'self')
                        .map((c) => ({ value: c.id, label: <span className="ltr">{c.domain}</span>, text: c.domain, hint: t(`certs.source.${c.source}` as MessageKey) })),
                    ]}
                  />
                </Field>
              </div>
              <Field label={t('inb.sni')} hint={d.tls?.cert_id || p === 'naive' ? undefined : t('inb.sniDefault')} optional>
                <input className="input ltr" value={d.tls?.sni ?? ''} onChange={(e) => patchTls({ sni: e.target.value })} placeholder={d.tls?.cert_id || p === 'naive' ? '' : 'www.bing.com'} />
              </Field>
              {!isTcpTls(p) && p !== 'trusttunnel' && (
                <Field label={t('inb.fingerprint')}>
                  <Select<string> ltr mono value={d.tls?.fingerprint || 'chrome'} onChange={(v) => patchTls({ fingerprint: v })} ariaLabel={t('inb.fingerprint')} options={FPS.map((f) => ({ value: f, label: f }))} />
                </Field>
              )}
              {p === 'naive' && !(certs.data ?? []).some((c) => c.source !== 'self') && (
                <p className={`${s.span2} ${s.infoNote}`}>
                  <AlertTriangle size={16} aria-hidden="true" />
                  <span>
                    {t('inb.naiveNoCert')}{' '}
                    <Link to="/certs" onClick={onClose}>
                      {t('inb.naiveGoCerts')}
                    </Link>
                  </span>
                </p>
              )}
              {p === 'masque' && (
                <div className={s.span2}>
                  <span className="field__label">{t('inb.alpn')}</span>
                  <div className={s.chipRow}>
                    {MASQUE_ALPNS.map((a) => {
                      const cur = d.tls?.alpn ?? [];
                      const on = cur.includes(a);
                      return (
                        <button key={a} type="button" className="pill mono" aria-pressed={on} onClick={() => patchTls({ alpn: on ? cur.filter((x) => x !== a) : [...cur, a] })}>
                          {a}
                        </button>
                      );
                    })}
                  </div>
                  {err('alpn') ? <span className="field__error">{err('alpn')}</span> : <span className="field__hint">{t('inb.masqueAlpn')}</span>}
                </div>
              )}
              {!!d.tls?.cert_id && p !== 'naive' && (
                <div className={`${s.span2} ${s.switchLine}`}>
                  <span>{t('inb.allowInsecure')}</span>
                  <Switch checked={!!d.tls?.allow_insecure} onChange={(v) => patchTls({ allow_insecure: v })} label={t('inb.allowInsecure')} />
                </div>
              )}
            </div>
          )}

          {stepId === 'dns' && (
            <div className={s.formGrid}>
              <DnsSetup
                domain={(d.settings.domain ?? '').toLowerCase().replace(/\.$/, '')}
                nsHost={(d.settings.ns_host ?? '').toLowerCase() || suggestNsHost(d.settings.domain ?? '')}
                port={d.port}
                inboundId={editing?.id}
                saved={!!editing && editing.settings?.domain === d.settings.domain}
              />
            </div>
          )}

          {stepId === 'keys' && (
            <div className={s.formGrid}>
              <div className={`${s.span2} ${s.keyBox}`}>
                <div className={s.keyHead}>
                  <span className="field__label">
                    <KeyRound size={15} /> {t('inb.privateKey')} / {t('inb.publicKey')}
                  </span>
                  <button type="button" className="btn btn--sm btn--primary" onClick={() => genWg(false)} disabled={genBusy}>
                    {genBusy ? <Loader2 size={15} className="spin" /> : <Sparkles size={15} />}
                    {t('inb.genWgKeys')}
                  </button>
                </div>
                <div className={s.keys}>
                  <label>
                    <small>{t('inb.privateKey')}</small>
                    <input
                      className="input ltr mono"
                      value={d.settings.private_key}
                      onChange={(e) => patchS({ private_key: e.target.value.trim(), public_key: '' })}
                      placeholder="auto"
                      spellCheck={false}
                      autoComplete="off"
                    />
                  </label>
                  <label>
                    <small>{t('inb.publicKey')}</small>
                    <code className="mono ltr">{d.settings.public_key || '—'}</code>
                  </label>
                </div>
                <span className="field__hint">{d.settings.private_key ? t('inb.wgKeysHint') : `${t('inb.keysAuto')} ${t('inb.wgKeysHint')}`}</span>
              </div>
              {p === 'amneziawg' && (
                <div className={`${s.span2} ${s.keyBox}`}>
                  <div className={s.keyHead}>
                    <span className="field__label">
                      <Shuffle size={15} /> {t('inb.awgParams')}
                    </span>
                    <span className={s.keyBtns}>
                      {d.settings.awg && (
                        <button type="button" className="btn btn--sm" onClick={() => patchS({ awg: null })}>
                          {t('inb.awgClear')}
                        </button>
                      )}
                      <button type="button" className="btn btn--sm btn--primary" onClick={() => genWg(true)} disabled={genBusy}>
                        {genBusy ? <Loader2 size={15} className="spin" /> : <Shuffle size={15} />}
                        {t('inb.awgGen')}
                      </button>
                    </span>
                  </div>
                  {d.settings.awg ? (
                    <div className={s.awgGrid}>
                      {(['jc', 'jmin', 'jmax', 's1', 's2', 'h1', 'h2', 'h3', 'h4'] as (keyof AwgParams)[]).map((k) => (
                        <label key={k} className={s.awgCell}>
                          <small className="mono">{k.toUpperCase()}</small>
                          <NumInput value={d.settings.awg![k]} onChange={(v) => patchAwg({ [k]: v })} min={0} invalid={!!err('awg')} />
                        </label>
                      ))}
                    </div>
                  ) : (
                    <span className="field__hint">{t('inb.awgAuto')}</span>
                  )}
                  {err('awg') ? <span className="field__error">{err('awg')}</span> : d.settings.awg && <span className="field__hint">{t('inb.awgRule')}</span>}
                </div>
              )}
            </div>
          )}

          {stepId !== 'protocol' && xrayWarns.length > 0 && (
            <div className={s.xrayWarns} role="status">
              {xrayWarns.map((w) => {
                const server = w.id === 0 ? t('inb.runMain') : nodes.find((x) => x.id === w.id)?.name ?? `#${w.id}`;
                return (
                  <div key={w.id} className={s.xrayWarnList}>
                    {w.block.length > 0 && (
                      <p className={s.warnNote}>
                        <AlertTriangle size={16} aria-hidden="true" />
                        <span>{t('inb.xrayBlock', { server: ltrIso(server), ver: ltrIso(w.version), list: xrayNeedsIso(w.block) })}</span>
                      </p>
                    )}
                    {w.skip.length > 0 && (
                      <p className={s.warnNote}>
                        <AlertTriangle size={16} aria-hidden="true" />
                        <span>{t('inb.xraySkip', { server: ltrIso(server), ver: ltrIso(w.version), list: xrayNeedsIso(w.skip) })}</span>
                      </p>
                    )}
                  </div>
                );
              })}
            </div>
          )}

          {stepId === 'review' && (
            <div className={s.review}>
              <div className={s.reviewHero}>
                <ProtoGlyph protocol={p} size={64} />
                <div>
                  <strong className="display" dir="auto">
                    {d.remark}
                  </strong>
                  <span className="mono ltr">{p === 'tun' ? `tun://${d.settings.tun_name}` : `${protoName(p).toLowerCase()}://${d.listen || '0.0.0.0'}:${d.port}`}</span>
                </div>
              </div>
              <div className={s.flowLine} aria-hidden="true">
                {flowNodes.map((x, i) => (
                  <span key={i} className={s.flowNode}>
                    {x}
                  </span>
                ))}
              </div>
              <dl className={s.reviewList}>
                {reviewRows.map(([k, v]) => (
                  <div key={k}>
                    <dt>{k}</dt>
                    <dd className="mono ltr">{v}</dd>
                  </div>
                ))}
              </dl>
              <LimitsNote protocol={p} ib={d} />
              {needsNetAdmin(p) && (
                <p className={s.warnNote}>
                  <AlertTriangle size={16} aria-hidden="true" />
                  <span>{t('inb.netAdminNote')}</span>
                </p>
              )}
              <p className={s.note}>{t('inb.review.hint')}</p>
              {serverErr && (
                <p className="field__error" role="alert">
                  {serverErr}
                </p>
              )}
            </div>
          )}
        </div>
    </Sheet>
  );
}
