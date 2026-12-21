import { useEffect, useRef, useState } from 'react';
import { AlertTriangle, CheckCircle2, Loader2, Radar, XCircle } from 'lucide-react';
import { api, ApiError } from '@/api/client';
import type { InboundInput } from '@/api/types';
import { CopyButton } from '@/components/misc';
import { useI18n, type MessageKey } from '@/i18n';
import { HINT_COMMANDS, portCheckTone, probeUrl, ufwCommand, type ExtState, type PortCheckResult } from '@/lib/portCheck';
import s from './Inbounds.module.css';

const STUB_OFF = 'sudo veilon dns-stub off';

/**
 * "Check port" in the inbound wizard: asks the panel whether the port is
 * free on the server and reachable from outside (node agents, public DNS
 * resolvers for DNS tunnels, and — for TCP — the admin's own browser).
 */
export function PortCheck({ draft, inboundId }: { draft: InboundInput; inboundId?: number }) {
  const { t, n } = useI18n();
  const [res, setRes] = useState<PortCheckResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [browserTrying, setBrowserTrying] = useState(false);
  const [err, setErr] = useState('');
  const seq = useRef(0);
  const key = `${draft.protocol}|${draft.port}|${draft.settings?.domain ?? ''}|${draft.network}|${(draft.tls?.alpn ?? []).join(',')}|${draft.settings?.upstream ?? ''}|${draft.settings?.udp ?? ''}`;

  // A changed port, protocol or domain makes the old result stale.
  useEffect(() => {
    seq.current++;
    setRes(null);
    setErr('');
    setBusy(false);
    setBrowserTrying(false);
  }, [key]);

  const run = async () => {
    const my = ++seq.current;
    setBusy(true);
    setErr('');
    setRes(null);
    try {
      let r = await api<PortCheckResult>('/inbounds/port-check', { method: 'POST', body: { ...draft, inbound_id: inboundId ?? 0, browser: true } });
      if (my !== seq.current) return;
      if (r.status === 'pending' && r.probe) {
        setRes(r);
        setBrowserTrying(true);
        const ctl = new AbortController();
        const timer = window.setTimeout(() => ctl.abort(), 6000);
        try {
          // The answer is opaque (no-cors); the panel saw the request or not.
          await fetch(probeUrl(window.location, r.probe), { mode: 'no-cors', cache: 'no-store', signal: ctl.signal, credentials: 'omit' });
        } catch {
          // a refused, filtered or untrusted connection: the panel decides
        } finally {
          window.clearTimeout(timer);
        }
        if (my !== seq.current) return;
        r = await api<PortCheckResult>('/inbounds/port-check', { query: { id: r.probe.id } });
        if (my !== seq.current) return;
        setBrowserTrying(false);
      }
      setRes(r);
    } catch (e) {
      if (my !== seq.current) return;
      setBrowserTrying(false);
      setErr(t('pc.err', { msg: e instanceof ApiError ? e.message : String(e) }));
    } finally {
      if (my === seq.current) setBusy(false);
    }
  };

  const port = n(draft.port, { useGrouping: false });
  const serverName = (r: PortCheckResult) => (r.local.server === 'node' ? t('pc.server.node', { name: r.local.node_name ?? '' }) : t('pc.server.main'));
  const protoText = (r: PortCheckResult) => (r.local.proto ? r.local.proto.toUpperCase() : [r.tcp && 'TCP', r.udp && 'UDP'].filter(Boolean).join(' + '));
  const extWord = (v: ExtState | undefined) => (v ? t(`pc.ext.${v}` as MessageKey) : '');

  const tone = res ? portCheckTone(res.status) : null;
  const ToneIcon = tone === 'good' ? CheckCircle2 : tone === 'bad' ? XCircle : AlertTriangle;

  return (
    <div className={`${s.span2} ${s.pcBox}`}>
      <div className={s.pcHead}>
        <button type="button" className="btn btn--sm" onClick={run} disabled={busy || !(draft.port >= 1 && draft.port <= 65535)}>
          {busy ? <Loader2 size={15} className="spin" /> : <Radar size={15} />}
          {busy ? t('pc.checking') : t('pc.btn')}
        </button>
        {!res && !busy && !err && <span className={s.pcMuted}>{t('pc.note')}</span>}
      </div>
      {err && <p className={s.errNote} role="alert">{err}</p>}
      {res && tone && (
        <div className={`${s.pcResult} ${tone === 'good' ? s.pcGood : tone === 'bad' ? s.pcBad : s.pcWarn}`} role="status" aria-live="polite">
          <p className={s.pcTitle}>
            {browserTrying ? <Loader2 size={16} className="spin" /> : <ToneIcon size={16} />}
            <strong>{browserTrying ? t('pc.browserTrying') : t(`pc.status.${res.status}` as MessageKey)}</strong>
            <span className="ltr mono">{port}</span>
          </p>
          <p>
            {t(`pc.local.${res.local.state}` as MessageKey, {
              proto: protoText(res),
              other: res.local.other ?? '',
              server: serverName(res),
              process: res.local.process || t('pc.unknownProc'),
            })}
          </p>
          {res.local.holders.length > 0 && res.local.state !== 'free' && (
            <p className={`${s.pcMuted} ltr mono`}>{res.local.holders.map((h) => `${h.proto} ${h.address}${h.process ? ` (${h.process})` : ''}`).join(' · ')}</p>
          )}
          {!res.dns && (res.external.tcp || res.external.udp) && res.status !== 'busy' && (
            <div className={s.pcExt}>
              <span className={s.pcLabel}>{t('pc.ext.title')}</span>
              {res.tcp && (
                <span className={s.pcChip}>
                  TCP: <b>{extWord(res.external.tcp)}</b>
                </span>
              )}
              {res.udp && (
                <span className={s.pcChip}>
                  UDP: <b>{extWord(res.external.udp)}</b>
                </span>
              )}
              {res.external.nodes.map((nd) => (
                <span key={nd.name} className={s.pcMuted}>
                  {t('pc.via.node', { name: nd.name })}: {[nd.tcp && `TCP ${extWord(nd.tcp)}`, nd.udp && `UDP ${extWord(nd.udp)}`].filter(Boolean).join(' · ')}
                </span>
              ))}
              {res.external.browser === 'reached' && <span className={s.pcMuted}>{t('pc.via.browserReached')}</span>}
              {res.external.browser === 'not_reached' && <span className={s.pcMuted}>{t('pc.via.browserNot')}</span>}
            </div>
          )}
          {res.dns && res.dns.result && (
            <div className={s.pcExt}>
              <span className={s.pcLabel}>{t('pc.dns.title')}</span>
              <span>{t(`pc.dns.${res.dns.result}` as MessageKey, { detail: res.dns.error ?? '' })}</span>
              {res.dns.resolvers.map((r) => (
                <span key={r.resolver} className={s.pcChip}>
                  <span className="ltr mono">{r.resolver}</span>: <b>{r.ok ? t('pc.res.ok') : t(`pc.res.${r.note ?? 'error'}` as MessageKey)}</b>
                </span>
              ))}
              {res.dns.resolvers.length > 0 && <span className={s.pcMuted}>{t('pc.dns.arrived', { n: n(res.dns.arrived), udp: n(res.dns.arrived_udp ?? 0), tcp: n(res.dns.arrived_tcp ?? 0) })}</span>}
              {res.dns.records.some((x) => !x.ok) && (
                <span className={s.pcMuted}>
                  {t('pc.dns.recordsBad', { list: res.dns.records.filter((x) => !x.ok).map((x) => x.id.toUpperCase().replace('NS_', 'NS ')).join(', ') })}
                </span>
              )}
            </div>
          )}
          {res.hints.length > 0 && (
            <ul className={s.pcHints}>
              {res.hints.map((h) => (
                <li key={h}>
                  <span>{t(`pc.hint.${h}` as MessageKey)}</span>
                  {HINT_COMMANDS.has(h) && (
                    <span className={s.pcCmd}>
                      <span className="ltr mono">{h === 'ufw' ? ufwCommand(res.port, res.tcp, res.udp) : STUB_OFF}</span>
                      <CopyButton text={h === 'ufw' ? ufwCommand(res.port, res.tcp, res.udp) : STUB_OFF} compact />
                    </span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}
