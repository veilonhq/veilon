import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, Loader2, RefreshCw, ShieldAlert, XCircle } from 'lucide-react';
import { api, ApiError } from '@/api/client';
import { CopyButton } from '@/components/misc';
import { useI18n, type MessageKey } from '@/i18n';
import s from './Inbounds.module.css';

/* The DNS records a DNS tunnel needs, a live check through public resolvers
 * and the state of the DNS port on the server (see the panel's
 * /dns-tunnel/* API). */

export interface DnsRecord {
  id: string;
  type: string;
  name: string;
  value: string;
  proxy_off: boolean;
  /** Another DNS tunnel inbound already needs this record (same NS host). */
  shared?: string;
}
export interface DnsOther {
  id: number;
  remark: string;
  domain: string;
  ns_host: string;
}
export interface DnsRecordsResp {
  domain: string;
  ns_host: string;
  ipv4: string;
  ipv6: string;
  records: DnsRecord[];
  zone?: string;
  others?: DnsOther[];
  conflict?: DnsOther | null;
  suggest?: string;
}
export interface DnsCheckItem {
  id: string;
  ok: boolean;
  found: string[];
  note?: string;
  detail?: string;
}
export interface DnsCheckResp extends DnsRecordsResp {
  ok: boolean;
  checks: DnsCheckItem[];
}
export interface DnsPortResp {
  port: number;
  state: 'free' | 'veilon' | 'stub' | 'busy';
  holders: { proto: string; address: string; process?: string }[] | null;
  resolved: boolean;
  stub_off: boolean;
  /** The panel may switch the stub itself (root); else the admin runs stub_command on the server. */
  can_switch?: boolean;
  stub_command?: string;
  router?: { mode: string; addresses: string[]; error?: string };
}

const CHECK_LABEL: Record<string, MessageKey> = {
  ns_a: 'dns.check.ns_a',
  ns_aaaa: 'dns.check.ns_aaaa',
  ns: 'dns.check.ns',
  reach: 'dns.check.reach',
};
const NOTE: Record<string, MessageKey> = {
  missing: 'dns.note.missing',
  wrong_value: 'dns.note.wrong_value',
  proxied: 'dns.note.proxied',
  no_parent: 'dns.note.no_parent',
  not_listening: 'dns.note.not_listening',
  no_answer: 'dns.note.no_answer',
  error: 'dns.note.error',
};

export function DnsSetup({ domain, nsHost, port, saved, inboundId }: { domain: string; nsHost: string; port: number; saved: boolean; inboundId?: number }) {
  const { t, n } = useI18n();
  const qc = useQueryClient();
  const q: Record<string, string | number> = { domain, ns_host: nsHost };
  if (inboundId) q.inbound_id = inboundId;
  const rec = useQuery({
    queryKey: ['dns-tunnel', 'records', domain, nsHost, inboundId ?? 0],
    queryFn: () => api<DnsRecordsResp>('/dns-tunnel/records', { query: q }),
    enabled: !!domain,
    staleTime: 10 * 60_000,
    retry: 0,
  });
  const portQ = useQuery({
    queryKey: ['dns-tunnel', 'port', port],
    queryFn: () => api<DnsPortResp>('/dns-tunnel/port', { query: { port } }),
    enabled: port > 0,
    retry: 0,
  });
  const [check, setCheck] = useState<DnsCheckResp | null>(null);
  const run = useMutation({
    mutationFn: () => api<DnsCheckResp>('/dns-tunnel/check', { query: q }),
    onSuccess: (r) => setCheck(r),
  });
  const stub = useMutation({
    mutationFn: () => api<DnsPortResp>('/dns-tunnel/stub', { method: 'POST', body: { action: 'disable' } }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['dns-tunnel', 'port'] }),
  });
  const [confirmStub, setConfirmStub] = useState(false);
  const info = check ?? rec.data;
  const records = info?.records ?? [];
  const toAdd = records.filter((r) => !r.shared);
  // Before the inbound is saved the router cannot serve its domain yet: leave that check out.
  const checks = (check?.checks ?? []).filter((c) => saved || !(c.id === 'reach' && c.note === 'not_listening'));
  const byId = Object.fromEntries(checks.map((c) => [c.id, c]));
  const reach = byId.reach;
  const p = portQ.data;

  return (
    <div className={`${s.span2} ${s.dnsBox}`}>
      <ol className={s.dnsGuide}>
        <li>{records.some((r) => r.shared) ? t('dns.guide1Shared') : t('dns.guide1')}</li>
        <li>{t('dns.guide2')}</li>
        <li>{t('dns.guide3')}</li>
      </ol>
      {info?.conflict && (
        <p className={s.errNote} role="alert">
          {t('dns.conflict', { domain: info.conflict.domain, name: info.conflict.remark })}{' '}
          {info.suggest && t('dns.domainSuggest', { domain: info.suggest })} {t('dns.newSubNs', { ns: info.conflict.ns_host })}
        </p>
      )}
      {info?.zone && !!records.length && (
        <p className={s.dnsZone}>
          {toAdd.length ? t('dns.addIn', { zone: info.zone }) : t('dns.nothingToAdd')}
        </p>
      )}
      {rec.isLoading && <Loader2 size={16} className="spin" />}
      {rec.isError && <p className={s.errNote}>{rec.error instanceof ApiError ? rec.error.message : t('dns.loadErr')}</p>}
      {!!records.length && (
        <div className={s.dnsTable} role="table" aria-label={t('dns.records')}>
          {records.map((r) => {
            const c = byId[r.id];
            const num = r.shared ? 0 : toAdd.indexOf(r) + 1;
            return (
              <div key={r.id} className={s.dnsRow} role="row">
                <span className={s.dnsState} aria-label={c ? (c.ok ? t('dns.ok') : t('dns.bad')) : ''}>
                  {c ? c.ok ? <CheckCircle2 size={16} className={s.good} /> : <XCircle size={16} className={s.bad} /> : <span className={s.dnsDot} />}
                </span>
                <span className={`${s.dnsType} mono`}>
                  {num > 0 && <span className={s.dnsNum}>{n(num)}.</span>} {r.type}
                </span>
                <span className="ltr mono">{r.name}</span>
                <CopyButton text={r.name} compact />
                <span aria-hidden="true">→</span>
                <span className="ltr mono">{r.value}</span>
                <CopyButton text={r.value} compact />
                {r.proxy_off && <span className={s.dnsBadge}>{t('dns.proxyOff')}</span>}
                {r.shared && <span className={`${s.dnsNote} ${s.dnsShared} ${s.span2}`}>{t('dns.shared', { name: r.shared })}</span>}
                {c && !c.ok && (
                  <span className={`${s.dnsNote} ${s.span2}`}>
                    {t(NOTE[c.note ?? 'error'] ?? 'dns.note.error')}
                    {c.found.length > 0 && <span className="ltr mono"> · {c.found.join(', ')}</span>}
                    {c.note === 'error' && c.detail && <span className="ltr mono"> · {c.detail}</span>}
                  </span>
                )}
              </div>
            );
          })}
        </div>
      )}
      {rec.data && !rec.data.ipv6 && <p className={s.infoNote}>{t('dns.noIPv6')}</p>}
      {!!info?.others?.length && <p className={s.infoNote}>{t('dns.multiNote', { ns: nsHost })}</p>}
      <div className={s.dnsActions}>
        <button type="button" className="btn btn--sm btn--primary" onClick={() => run.mutate()} disabled={run.isPending || !domain}>
          {run.isPending ? <Loader2 size={15} className="spin" /> : <RefreshCw size={15} />}
          {t('dns.checkBtn')}
        </button>
        {run.isError && <span className={s.errNote}>{run.error instanceof ApiError ? run.error.message : t('dns.loadErr')}</span>}
      </div>
      {check && (
        <div className={s.dnsChecks}>
          {checks.map((c) => (
            <p key={c.id} className={c.ok ? s.good : s.bad}>
              {c.ok ? <CheckCircle2 size={15} /> : <XCircle size={15} />} {t(CHECK_LABEL[c.id] ?? 'dns.check.reach')}
              {!c.ok && <> — {t(NOTE[c.note ?? 'error'] ?? 'dns.note.error')}</>}
            </p>
          ))}
          {!reach && !saved && <p className={s.infoNote}>{t('dns.reachAfterSave')}</p>}
          {checks.some((c) => !c.ok) && <p className={s.infoNote}>{t('dns.propagation')}</p>}
        </div>
      )}
      {p && (
        <div className={s.dnsPort}>
          {p.state === 'busy' ? <ShieldAlert size={16} className={s.bad} /> : <CheckCircle2 size={16} className={s.good} />}
          <span>
            {t(`dns.port.${p.state}` as MessageKey, {
              port: n(p.port, { useGrouping: false }),
              who: (p.holders ?? []).map((h) => `${h.proto} ${h.address}${h.process ? ` (${h.process})` : ''}`).join(', '),
            })}
          </span>
          {p.state === 'stub' && !p.stub_off && p.resolved && p.can_switch === false && p.stub_command && (
            <span className={s.dnsConfirm}>
              <span>{t('dns.stubCmd')}</span>
              <span className="ltr mono">{p.stub_command}</span>
              <CopyButton text={p.stub_command} compact />
            </span>
          )}
          {p.stub_off && p.can_switch === false && p.stub_command && (
            <span className={s.dnsConfirm}>
              <span>{t('dns.stubUndoCmd')}</span>
              <span className="ltr mono">{p.stub_command}</span>
              <CopyButton text={p.stub_command} compact />
            </span>
          )}
          {p.state === 'stub' && !p.stub_off && p.resolved && p.can_switch !== false && (
            <>
              {!confirmStub ? (
                <button type="button" className="btn btn--sm" onClick={() => setConfirmStub(true)}>
                  {t('dns.stubOff')}
                </button>
              ) : (
                <span className={s.dnsConfirm}>
                  <span>{t('dns.stubConfirm')}</span>
                  <button type="button" className="btn btn--sm btn--primary" disabled={stub.isPending} onClick={() => stub.mutate(undefined, { onSettled: () => setConfirmStub(false) })}>
                    {stub.isPending ? <Loader2 size={15} className="spin" /> : null}
                    {t('dns.stubYes')}
                  </button>
                  <button type="button" className="btn btn--sm btn--ghost" onClick={() => setConfirmStub(false)}>
                    {t('common.cancel')}
                  </button>
                </span>
              )}
            </>
          )}
          {stub.isError && <span className={s.errNote}>{stub.error instanceof ApiError ? stub.error.message : t('dns.loadErr')}</span>}
          {stub.isSuccess && <span className={s.good}>{t('dns.stubDone')}</span>}
        </div>
      )}
      <p className={s.infoNote}>{t('dns.usersNote')}</p>
    </div>
  );
}
