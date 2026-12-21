import { AlertTriangle } from 'lucide-react';
import type { Protocol, InboundSettings } from '@/api/types';
import { protoLimits } from '@/lib/protocols';
import { useI18n, type MessageKey } from '@/i18n';
import s from './Inbounds.module.css';

/* What an inbound of this protocol cannot do (inbounds.Limits on the
 * server), shown on the protocol choice, the review step and the inbound
 * card, so the admin knows before and after creating it. */
export function LimitsNote({ protocol, ib, title = true, id }: { protocol: Protocol; ib?: { listen?: string; settings?: Partial<InboundSettings> | null }; title?: boolean; id?: string }) {
  const { t } = useI18n();
  const lim = protoLimits(protocol, ib);
  if (!lim.length) return null;
  return (
    <div className={s.limBox} id={id} role="note" aria-label={t('lim.title')}>
      {title && (
        <strong className={s.limTitle}>
          <AlertTriangle size={15} aria-hidden="true" /> {t('lim.title')}
        </strong>
      )}
      <ul className={s.limList}>
        {lim.map((x) => (
          <li key={x}>{t(`lim.${x}` as MessageKey)}</li>
        ))}
      </ul>
    </div>
  );
}
