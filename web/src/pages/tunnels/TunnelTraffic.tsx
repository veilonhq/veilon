import { ArrowDown, ArrowUp } from 'lucide-react';
import { useTunnelTraffic } from '@/api/hooks';
import type { Tunnel } from '@/api/types';
import { TrafficChart } from '@/components/TrafficChart';
import { Skeleton } from '@/components/misc';
import { useI18n } from '@/i18n';
import s from './Tunnels.module.css';

/** Why the entry server does not count this tunnel's traffic ('' = it does
 * or nothing is known yet). */
export function trafficOff(x: Tunnel, t: ReturnType<typeof useI18n>['t']): string {
  const en = x.status.entry;
  if (!en) return '';
  if (en.count_error) return t('tun.trafficOff', { why: en.count_error });
  if (!en.counted) return t('tun.trafficOld');
  return '';
}

/** A tunnel's traffic for its detail sheet: totals, the last 30 days and
 * every port's share. */
export function TunnelTraffic({ tunnel: x }: { tunnel: Tunnel }) {
  const { t, bytes } = useI18n();
  const q = useTunnelTraffic(x.id, 30);
  const tot = q.data?.total ?? x.traffic;
  const off = trafficOff(x, t);
  return (
    <section className={s.traffic} aria-label={t('tun.traffic')}>
      <div className={s.trafficHead}>
        <strong>{t('tun.traffic')}</strong>
        <span className={s.trafficTotals}>
          <span title={t('tun.trafficDown')}>
            <ArrowDown size={13} aria-hidden="true" />
            <bdi>{bytes(tot?.down ?? 0)}</bdi>
          </span>
          <span title={t('tun.trafficUp')}>
            <ArrowUp size={13} aria-hidden="true" />
            <bdi>{bytes(tot?.up ?? 0)}</bdi>
          </span>
          <small>{t('tun.trafficTotal')}</small>
        </span>
      </div>
      {off && <p className={s.warn}>{off}</p>}
      <div className={s.trafficChart}>
        <small>
          {t('tun.traffic30')}
          {q.data && (
            <bdi>
              {' · '}↓ {bytes(q.data.down)} · ↑ {bytes(q.data.up)}
            </bdi>
          )}
        </small>
        {q.data ? <TrafficChart points={q.data.points} range="30d" bucketSec={86400} height={150} /> : <Skeleton h={150} r={14} />}
      </div>
      {tot && tot.forwards.length > 0 ? (
        <div className={s.trafficPorts}>
          <small>{t('tun.trafficPerPort')}</small>
          <ul>
            {tot.forwards.map((f) => (
              <li key={`${f.listen}/${f.proto}`}>
                <bdi dir="ltr">
                  {f.listen}/{f.proto}
                </bdi>
                <span>
                  <bdi>↓ {bytes(f.down)}</bdi>
                  <bdi>↑ {bytes(f.up)}</bdi>
                </span>
              </li>
            ))}
          </ul>
        </div>
      ) : (
        <span className={s.muted}>{t('tun.trafficNone')}</span>
      )}
      <p className={s.note}>{t('tun.trafficNote')}</p>
    </section>
  );
}
