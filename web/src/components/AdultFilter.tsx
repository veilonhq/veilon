import type { AdultMode } from '@/api/types';
import { useI18n } from '@/i18n';

const MODES: AdultMode[] = ['inherit', 'on', 'off'];

/**
 * Tri-state adult content filter of a user or group: inherit (the group's,
 * then the global setting), on, off.
 */
export function AdultFilterField({ value, onChange, inheritFrom, wg }: { value: AdultMode; onChange: (v: AdultMode) => void; inheritFrom: 'group' | 'global'; wg?: boolean }) {
  const { t } = useI18n();
  return (
    <fieldset className="adultField" data-adult-filter="">
      <legend className="field__label">{t('adult.title')}</legend>
      <div className="seg seg--wrap" role="radiogroup" aria-label={t('adult.title')}>
        {MODES.map((m) => (
          <button type="button" role="radio" key={m} aria-checked={value === m} onClick={() => onChange(m)}>
            {t(`adult.${m}`)}
          </button>
        ))}
      </div>
      <small className="field__hint">{t(inheritFrom === 'group' ? 'adult.hintUser' : 'adult.hintGroup')}</small>
      {wg && value !== 'off' && <small className="field__hint">{t('adult.wgNote')}</small>}
    </fieldset>
  );
}
