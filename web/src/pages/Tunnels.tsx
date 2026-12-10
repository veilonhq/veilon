import { Activity, ArrowDown, ArrowLeftRight, ArrowUp, BarChart3, Cable, Plus, Server, TriangleAlert, Waypoints } from 'lucide-react';
import { Link, useSearchParams } from 'react-router-dom';
import { useInbounds, useNodes, useTunnels } from '@/api/hooks';
import type { Tunnel } from '@/api/types';
import { EmptyState, ErrorState, PageHeader, Skeleton } from '@/components/misc';
import { useI18n } from '@/i18n';
import { TunnelSheet, protoLabel } from './tunnels/TunnelSheet';
import { trafficOff } from './tunnels/TunnelTraffic';
import s from './tunnels/Tunnels.module.css';

export default function TunnelsPage() {
  const { t, n } = useI18n();
  const q = useTunnels();
  const nodesQ = useNodes();
  const ibQ = useInbounds();
  const [params, setParams] = useSearchParams();
  const editId = Number(params.get('t')) || null;
  const creating = params.get('new') === '1';
  const editing = editId ? (q.data?.find((x) => x.id === editId) ?? null) : null;
  const go = (k: 't' | 'new' | null, v?: string) => {
    const p = new URLSearchParams(params);
    p.delete('t');
    p.delete('new');
    if (k && v) p.set(k, v);
    setParams(p);
  };
  const list = q.data ?? [];
  const nodes = nodesQ.data ?? [];
  const up = list.filter((x) => x.status.state === 'up').length;
  const newBtn = (
    <button className="btn btn--primary" onClick={() => go('new', '1')} disabled={nodesQ.isSuccess && nodes.length === 0}>
      <Plus size={18} />
      {t('tun.new')}
    </button>
  );

  return (
    <div>
      <PageHeader
        eyebrow={q.data ? (list.length ? t('tun.sum', { up: n(up), n: n(list.length) }) : t('tun.count', { n: n(0) })) : undefined}
        title={t('tun.title')}
        actions={newBtn}
      />
      <p className={s.intro}>{t('tun.intro')}</p>
      {nodesQ.isSuccess && nodes.length === 0 && (
        <div className={s.needNode} role="note">
          <Server size={18} aria-hidden="true" />
          <span>{t('tun.needNode')}</span>
          <Link to="/nodes">{t('tun.toNodes')}</Link>
        </div>
      )}
      {q.isError ? (
        <ErrorState error={q.error} onRetry={() => q.refetch()} />
      ) : q.isPending ? (
        <div className={s.grid}>
          {[0, 1].map((i) => (
            <Skeleton key={i} h={240} r={26} />
          ))}
        </div>
      ) : list.length === 0 ? (
        <EmptyState kind="gates" title={t('tun.empty')} body={t('tun.emptyBody')} action={nodes.length ? newBtn : undefined} />
      ) : (
        <div className={s.grid}>
          {list.map((x) => (
            <TunnelCard key={x.id} tunnel={x} onOpen={() => go('t', String(x.id))} />
          ))}
        </div>
      )}
      <TunnelSheet open={creating || !!editing} tunnel={editing} onClose={() => go(null)} nodes={nodes} tunnels={list} inbounds={ibQ.data ?? []} onCreated={(id) => go('t', String(id))} />
    </div>
  );
}

function TunnelCard({ tunnel: x, onOpen }: { tunnel: Tunnel; onOpen: () => void }) {
  const { t, n, bytes } = useI18n();
  const off = trafficOff(x, t);
  const st = x.status;
  const fwds = x.forwards;
  const shown = fwds.slice(0, 6);
  return (
    <div className={`${s.card} ${s['s_' + st.state]}`}>
      <button type="button" className={s.cardOpen} onClick={onOpen} aria-label={t('tun.open', { name: x.name })} />
      <span className={s.top}>
        <span className={s.beacon} aria-hidden="true">
          <Cable size={18} />
        </span>
        <span className={s.head}>
          <strong className={s.name}>{x.name}</strong>
          <span className={s.proto}>
            <bdi>{protoLabel(x.protocol)}</bdi>
            <span className={`${s.tr} ltr`}>{x.options.mode === 'forward' ? 'forward' : x.options.transport}</span>
          </span>
        </span>
        <span className={s.status}>
          <i aria-hidden="true" />
          {t(`tun.st.${st.state}`)}
        </span>
      </span>

      <span className={s.route}>
        <span className={s.end}>
          <small>{t('tun.entry')}</small>
          <b>{x.entry_node_id === 0 ? t('tun.main') : x.entry_name}</b>
        </span>
        <span className={s.wire} aria-hidden="true">
          <span className={s.pulse} />
          <ArrowLeftRight size={14} />
        </span>
        <span className={`${s.end} ${s.endExit}`}>
          <small>{t('tun.exit')}</small>
          <b>{x.exit_node_id === 0 ? t('tun.main') : x.exit_name}</b>
        </span>
      </span>

      {st.error && st.state !== 'up' && (
        <span className={s.err}>
          <TriangleAlert size={14} aria-hidden="true" />
          <span className="ltr">{st.error}</span>
        </span>
      )}
      {!!st.needs_update?.length && <span className={s.err}>{t('tun.needsUpdate', { list: st.needs_update.join('، ') })}</span>}

      <span className={s.metrics}>
        <span className={s.metric}>
          <small>
            <Activity size={12} aria-hidden="true" />
            {t('tun.latency')}
          </small>
          <b>{st.state === 'up' ? <bdi dir="ltr">{n(st.latency_ms)} ms</bdi> : '—'}</b>
        </span>
        <span className={s.metric}>
          <small>
            <Waypoints size={12} aria-hidden="true" />
            {t('tun.ports')}
          </small>
          <b>{n(fwds.length)}</b>
        </span>
        <span className={`${s.metric} ${s.metricWide}`} title={off || t('tun.trafficNote')} data-traffic>
          <small>
            <BarChart3 size={12} aria-hidden="true" />
            {t('tun.traffic')}
          </small>
          <b className={s.updown}>
            <span>
              <ArrowDown size={12} aria-label={t('tun.trafficDown')} />
              <bdi>{bytes(x.traffic?.down ?? 0)}</bdi>
            </span>
            <span>
              <ArrowUp size={12} aria-label={t('tun.trafficUp')} />
              <bdi>{bytes(x.traffic?.up ?? 0)}</bdi>
            </span>
          </b>
        </span>
      </span>

      <span className={s.chips}>
        {shown.length ? (
          shown.map((f, i) => (
            <span key={i} className={`${s.chip} ${f.inbound_id ? s.chipIb : ''}`} title={f.inbound_id ? t('tun.viaInbound', { name: x.inbounds.find((b) => b.id === f.inbound_id)?.remark ?? '' }) : undefined}>
              <bdi dir="ltr">
                {f.listen} → {f.target === '127.0.0.1' ? '' : f.target + ':'}
                {f.target_port}/{f.proto}
              </bdi>
            </span>
          ))
        ) : (
          <span className={s.muted}>{t('tun.noPorts')}</span>
        )}
        {fwds.length > shown.length && <span className={s.chip}>+{n(fwds.length - shown.length)}</span>}
      </span>
    </div>
  );
}
