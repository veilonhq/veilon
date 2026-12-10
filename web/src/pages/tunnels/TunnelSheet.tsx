import { ArrowLeft, ArrowRight, Check, Loader2, Plus, RotateCw, Trash2, TriangleAlert, X } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { ApiError } from '@/api/client';
import { useDeleteTunnel, useRestartTunnel, useSaveTunnel, useSettings } from '@/api/hooks';
import type { Inbound, Tunnel, TunnelForward, TunnelInput, TunnelProtocol, VNode } from '@/api/types';
import { Field, Switch } from '@/components/misc';
import { Sheet } from '@/components/Overlay';
import { Select } from '@/components/Select';
import { useI18n, type MessageKey } from '@/i18n';
import { carries, controlOn, inboundHolder, realIPCapable, TRANSPORTS, TUNNEL_PROTOCOLS, tunnelHolder, usesSNI } from '@/lib/tunnels';
import { okNodeAddr } from '../nodes/NodeSheet';
import { confirmAction, toast } from '@/store/feedback';
import u from '../users/Users.module.css';
import s from './Tunnels.module.css';
import { TunnelTraffic } from './TunnelTraffic';

const LABELS: Record<TunnelProtocol, string> = {
  backhaul: 'Backhaul',
  rathole: 'Rathole',
  gost: 'GOST',
  xray_reverse: 'Xray reverse',
  frp: 'frp',
  chisel: 'Chisel',
  hysteria2: 'Hysteria 2',
  tuic: 'TUIC',
  kcptun: 'kcptun (KCP)',
  udp2raw: 'udp2raw',
  ssh: 'SSH',
};
export const protoLabel = (p: TunnelProtocol) => LABELS[p] ?? p;

type Step = 'protocol' | 'servers' | 'ports' | 'review';

interface Props {
  open: boolean;
  tunnel: Tunnel | null;
  onClose: () => void;
  nodes: VNode[];
  tunnels: Tunnel[];
  inbounds: Inbound[];
  onCreated: (id: number) => void;
}

const toDigits = (v: string) => v.replace(/[۰-۹]/g, (c) => String(c.charCodeAt(0) - 0x6f0)).replace(/[٠-٩]/g, (c) => String(c.charCodeAt(0) - 0x660)).replace(/\D/g, '');
const num = (v: string) => (toDigits(v) === '' ? 0 : Number(toDigits(v)));
const okPort = (p: number) => Number.isInteger(p) && p >= 1 && p <= 65535;

function blank(nodes: VNode[]): TunnelInput {
  return {
    name: '',
    protocol: 'backhaul',
    entry_node_id: 0,
    exit_node_id: nodes[0]?.id ?? 0,
    entry_address: '',
    exit_address: '',
    control_port: 0,
    forwards: [],
    options: { transport: 'tcp', mode: 'relay', sni: '', pool: 8, mux_con: 8, nodelay: true },
    enabled: true,
  };
}

export function TunnelSheet({ open, tunnel, onClose, nodes, tunnels, inbounds, onCreated }: Props) {
  const { t, n, dir, lang } = useI18n();
  const BackIcon = dir === 'rtl' ? ArrowRight : ArrowLeft;
  const NextIcon = dir === 'rtl' ? ArrowLeft : ArrowRight;
  const save = useSaveTunnel();
  const del = useDeleteTunnel();
  const restart = useRestartTunnel();
  const settings = useSettings();
  const editing = !!tunnel;
  const steps: Step[] = editing ? ['servers', 'ports', 'review'] : ['protocol', 'servers', 'ports', 'review'];
  const [step, setStep] = useState(0);
  const [d, setD] = useState<TunnelInput>(() => blank(nodes));
  const [touched, setTouched] = useState(false);
  const [serverErr, setServerErr] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setStep(0);
    setTouched(false);
    setServerErr(null);
    if (tunnel) {
      setD({
        name: tunnel.name,
        protocol: tunnel.protocol,
        entry_node_id: tunnel.entry_node_id,
        exit_node_id: tunnel.exit_node_id,
        entry_address: tunnel.entry_address,
        exit_address: tunnel.exit_address,
        control_port: tunnel.control_port,
        forwards: tunnel.forwards.filter((f) => !f.inbound_id),
        options: { transport: tunnel.options.transport, mode: tunnel.options.mode || 'relay', sni: tunnel.options.sni ?? '', pool: tunnel.options.pool ?? 8, mux_con: tunnel.options.mux_con ?? 8, nodelay: tunnel.options.nodelay ?? true },
        enabled: tunnel.enabled,
      });
    } else setD(blank(nodes));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, tunnel?.id]);

  // Nodes may load after the sheet opened (a direct link): pick the first
  // one as the exit then, so the two ends differ.
  useEffect(() => {
    if (open && !tunnel && nodes.length && d.entry_node_id === d.exit_node_id) setD((v) => ({ ...v, exit_node_id: nodes.find((x) => x.id !== v.entry_node_id)?.id ?? v.exit_node_id }));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, nodes.length]);

  const stepId = steps[Math.min(step, steps.length - 1)];
  const p = d.protocol;
  const mode = p === 'gost' ? d.options.mode || 'relay' : '';
  const ctrlOn = controlOn(p, mode);
  const servers = [{ id: 0, name: t('tun.main') }, ...nodes.map((x) => ({ id: x.id, name: x.name }))];
  const srvName = (id: number) => servers.find((x) => x.id === id)?.name ?? `#${id}`;
  const patch = (x: Partial<TunnelInput>) => setD((v) => ({ ...v, ...x }));
  const patchO = (x: Partial<TunnelInput['options']>) => setD((v) => ({ ...v, options: { ...v.options, ...x } }));
  const setFwd = (i: number, x: Partial<TunnelForward>) => setD((v) => ({ ...v, forwards: v.forwards.map((f, k) => (k === i ? { ...f, ...x } : f)) }));
  const autoFwds = tunnel?.forwards.filter((f) => f.inbound_id) ?? [];

  const pickProtocol = (np: TunnelProtocol) => setD((v) => ({ ...v, protocol: np, options: { ...v.options, transport: TRANSPORTS[np][0], mode: 'relay' } }));

  /** Who holds `port` on server `srv` (inbounds, other tunnels, the panel). */
  const holder = (srv: number, port: number): string | null => {
    if (srv === 0 && settings.data?.panel_port === port) return t('tun.reserved');
    const node = nodes.find((x) => x.id === srv);
    if (node && node.api_port === port) return t('tun.reserved');
    const ib = inboundHolder(inbounds, srv, port);
    if (ib) return t('tun.byInbound', { name: ib.remark });
    const th = tunnelHolder(tunnels, srv, port, tunnel?.id);
    if (th) return th.inbound ? t('tun.byInbound', { name: th.inbound }) : t('tun.byTunnel', { name: th.tunnel });
    return null;
  };
  const taken = (srv: number, port: number) => {
    const h = holder(srv, port);
    return h ? t('tun.portTaken', { port: n(port, { useGrouping: false }), server: srvName(srv), what: h }) : null;
  };

  const errors = useMemo(() => {
    const e: Record<string, string> = {};
    const name = d.name.trim();
    if (!name || name.length > 64) e.name = t('tun.nameErr');
    else {
      const o = tunnels.find((x) => x.id !== tunnel?.id && x.name.trim().toLowerCase() === name.toLowerCase());
      if (o) e.name = t('tun.nameTaken', { name: o.name });
    }
    if (d.entry_node_id === d.exit_node_id) e.exit = t('tun.sameServer');
    if (d.entry_address && !okNodeAddr(d.entry_address)) e.entry_address = t('tun.addrErr');
    if (d.exit_address && !okNodeAddr(d.exit_address)) e.exit_address = t('tun.addrErr');
    const ctrlSrv = ctrlOn === 'exit' ? d.exit_node_id : d.entry_node_id;
    if (ctrlOn && d.control_port) {
      if (!okPort(d.control_port)) e.control = t('tun.portErr');
      else {
        const x = taken(ctrlSrv, d.control_port);
        if (x) e.control = x;
      }
    }
    const seen = new Set<string>();
    d.forwards.forEach((f, i) => {
      if (!okPort(f.listen) || !okPort(f.target_port)) e['f' + i] = t('tun.portErr');
      else if (seen.has(`${f.listen}/${f.proto}`) || autoFwds.some((a) => a.listen === f.listen)) e['f' + i] = t('tun.fwdDup');
      else if (!carries(p, d.options.transport, f.proto)) e['f' + i] = t('tun.l4No', { l4: f.proto.toUpperCase() });
      else if (ctrlOn === 'entry' && f.listen === d.control_port) e['f' + i] = t('tun.fwdDup');
      else {
        const x = taken(d.entry_node_id, f.listen);
        if (x) e['f' + i] = x;
      }
      if (f.target && !okNodeAddr(f.target)) e['f' + i] = t('tun.addrErr');
      seen.add(`${f.listen}/${f.proto}`);
    });
    return e;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [d, tunnels, inbounds, nodes, settings.data, tunnel?.id, t, n]);

  const stepErrs: Record<Step, string[]> = {
    protocol: [],
    servers: ['name', 'exit', 'entry_address', 'exit_address'],
    ports: ['control', ...d.forwards.map((_, i) => 'f' + i)],
    review: [],
  };
  const stepOk = (st: Step) => stepErrs[st].every((k) => !errors[k]);
  const showErr = (k: string) => (touched || k.startsWith('f') || k === 'control' || k === 'exit' ? errors[k] : undefined);

  const next = () => {
    setTouched(true);
    if (!stepOk(stepId)) return;
    setTouched(false);
    setStep((x) => Math.min(x + 1, steps.length - 1));
  };

  const submit = () => {
    setTouched(true);
    if (!steps.every(stepOk)) return;
    setServerErr(null);
    const body: Partial<TunnelInput> = {
      ...d,
      name: d.name.trim(),
      entry_address: d.entry_address.trim(),
      exit_address: d.exit_address.trim(),
      control_port: ctrlOn ? d.control_port : 0,
      forwards: d.forwards.map((f) => ({ ...f, target: f.target.trim() || '127.0.0.1' })),
      options: { ...d.options, mode: p === 'gost' ? mode : undefined, sni: d.options.sni?.trim() || undefined },
    };
    if (editing && tunnel?.protocol === p) delete body.protocol;
    save.mutate(
      { id: tunnel?.id ?? null, body },
      {
        onSuccess: (r) => {
          toast.success(editing ? t('tun.saved') : t('tun.created'));
          if (editing) onClose();
          else onCreated(r.id);
        },
        onError: (x) => {
          if (x instanceof ApiError && x.code === 'in_use') {
            const list = (x.details?.inbounds as string[] | undefined) ?? [];
            setServerErr(list.length ? t('tun.inUse', { list: list.join(lang === 'fa' ? '، ' : ', ') }) : x.message);
            return;
          }
          setServerErr((x as Error).message);
        },
      },
    );
  };

  const remove = async () => {
    if (!tunnel) return;
    const ok = await confirmAction({ title: t('tun.deleteTitle', { name: tunnel.name }), body: t('tun.deleteBody'), danger: true, confirmLabel: t('common.delete') });
    if (!ok) return;
    del.mutate(tunnel.id, {
      onSuccess: () => {
        toast.success(t('tun.deleted'));
        onClose();
      },
      onError: (x) => {
        if (x instanceof ApiError && x.code === 'in_use') {
          const list = (x.details?.inbounds as string[] | undefined) ?? [];
          toast.error(t('common.error'), t('tun.inUse', { list: list.join(lang === 'fa' ? '، ' : ', ') }));
          return;
        }
        toast.error(t('common.error'), (x as Error).message);
      },
    });
  };

  const doRestart = async () => {
    if (!tunnel) return;
    const ok = await confirmAction({ title: t('tun.restartTitle', { name: tunnel.name }), body: t('tun.restartBody'), confirmLabel: t('tun.restart') });
    if (!ok) return;
    restart.mutate(tunnel.id, {
      onSuccess: () => toast.success(t('tun.restarted')),
      onError: (x) => toast.error(t('common.error'), (x as Error).message),
    });
  };

  const last = step === steps.length - 1;
  const busy = save.isPending;
  const carriesList = (pp: TunnelProtocol) => {
    const all = TRANSPORTS[pp];
    const tcp = all.some((x) => carries(pp, x, 'tcp'));
    const udp = all.some((x) => carries(pp, x, 'udp'));
    return [tcp && 'TCP', udp && 'UDP'].filter(Boolean).join(' · ');
  };

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title={editing ? t('tun.edit') : t('tun.new')}
      subtitle={editing ? tunnel?.name : protoLabel(p)}
      width={620}
      footer={
        <>
          {editing && step === 0 && (
            <button type="button" className="btn btn--danger-ghost" onClick={remove} style={{ marginInlineEnd: 'auto' }}>
              <Trash2 size={16} />
              {t('common.delete')}
            </button>
          )}
          {editing && step === 0 && tunnel?.enabled && (
            <button type="button" className="btn btn--ghost" onClick={doRestart} disabled={restart.isPending} title={t('tun.restartBody')}>
              <RotateCw size={16} />
              {t('tun.restart')}
            </button>
          )}
          {step > 0 ? (
            <button type="button" className="btn" onClick={() => setStep((x) => x - 1)}>
              <BackIcon size={16} />
              {t('common.back')}
            </button>
          ) : (
            <button type="button" className="btn" onClick={onClose}>
              {t('common.cancel')}
            </button>
          )}
          {last ? (
            <button type="button" className="btn btn--primary" onClick={submit} disabled={busy}>
              {busy ? <Loader2 size={17} className="spin" /> : <Check size={17} />}
              {busy ? t('common.saving') : editing ? t('common.save') : t('common.create')}
            </button>
          ) : (
            <button type="button" className="btn btn--primary" onClick={next} disabled={touched && !stepOk(stepId)}>
              {t('common.next')}
              <NextIcon size={16} />
            </button>
          )}
        </>
      }
    >
      <div className={u.form}>
        <ol className={s.stepper} aria-label={t('tun.title')}>
          {steps.map((st, i) => (
            <li key={st} className={i === step ? s.stepOn : i < step ? s.stepDone : ''}>
              <span>{i < step ? <Check size={12} strokeWidth={3} /> : n(i + 1)}</span>
              <em>{t(`tun.step.${st}` as MessageKey)}</em>
            </li>
          ))}
        </ol>
        {serverErr && (
          <div className={u.formErr} role="alert">
            {serverErr}
          </div>
        )}
        {editing && tunnel?.status.error && tunnel.status.state !== 'up' && step === 0 && (
          <div className={s.stateErr} role="status">
            <TriangleAlert size={16} aria-hidden="true" />
            <span className="ltr">{tunnel.status.error}</span>
          </div>
        )}

        {editing && tunnel && step === 0 && <TunnelTraffic tunnel={tunnel} />}

        {stepId === 'protocol' && (
          <div className={s.tiles} role="radiogroup" aria-label={t('tun.pickProtocol')}>
            {TUNNEL_PROTOCOLS.map((pp) => (
              <button key={pp} type="button" role="radio" aria-checked={p === pp} className={`${s.tile} ${p === pp ? s.tileOn : ''}`} onClick={() => pickProtocol(pp)}>
                <span className={s.tileHead}>
                  <strong>{protoLabel(pp)}</strong>
                  {p === pp && (
                    <span className={s.tileCheck}>
                      <Check size={13} strokeWidth={3} />
                    </span>
                  )}
                </span>
                <span className={s.tileBody}>{t(`tun.p.${pp}` as MessageKey)}</span>
                <span className={s.tileFoot}>
                  <span className="chip">{controlOn(pp, 'relay') === 'entry' ? t('tun.dir.reverse') : t('tun.dir.direct')}</span>
                  <span className="chip ltr">{carriesList(pp)}</span>
                </span>
              </button>
            ))}
          </div>
        )}

        {stepId === 'servers' && (
          <>
            <Field label={t('tun.name')} error={showErr('name')}>
              <input className="input" value={d.name} onChange={(e) => patch({ name: e.target.value })} maxLength={64} data-autofocus aria-invalid={!!showErr('name')} placeholder="IR → DE" />
            </Field>
            <div className={s.pair}>
              <Field label={t('tun.entry')} hint={t('tun.entryHint')}>
                <Select value={d.entry_node_id} onChange={(v) => patch({ entry_node_id: v })} options={servers.map((x) => ({ value: x.id, label: x.name }))} ariaLabel={t('tun.entry')} />
              </Field>
              <Field label={t('tun.exit')} hint={t('tun.exitHint')} error={showErr('exit')}>
                <Select value={d.exit_node_id} onChange={(v) => patch({ exit_node_id: v })} options={servers.map((x) => ({ value: x.id, label: x.name }))} ariaLabel={t('tun.exit')} invalid={!!errors.exit} />
              </Field>
            </div>
            <div className={s.pair}>
              <Field label={t('tun.entryAddr')} hint={t('tun.addrHint')} error={showErr('entry_address')} optional>
                <input className="input ltr" dir="ltr" value={d.entry_address} onChange={(e) => patch({ entry_address: e.target.value })} autoCapitalize="off" spellCheck={false} />
              </Field>
              <Field label={t('tun.exitAddr')} hint={t('tun.addrHint')} error={showErr('exit_address')} optional>
                <input className="input ltr" dir="ltr" value={d.exit_address} onChange={(e) => patch({ exit_address: e.target.value })} autoCapitalize="off" spellCheck={false} />
              </Field>
            </div>
            <div className={u.switchRow}>
              <span>
                <strong>{t('tun.enabled')}</strong>
                <small>{t('tun.enabledHint')}</small>
              </span>
              <Switch checked={d.enabled} onChange={(v) => patch({ enabled: v })} label={t('tun.enabled')} />
            </div>
          </>
        )}

        {stepId === 'ports' && (
          <>
            {p === 'gost' && (
              <Field label={t('tun.mode')}>
                <div className="seg" role="radiogroup" aria-label={t('tun.mode')}>
                  {(['relay', 'forward'] as const).map((m) => (
                    <button key={m} type="button" role="radio" aria-checked={mode === m} onClick={() => patchO({ mode: m })}>
                      {t(`tun.mode.${m}`)}
                    </button>
                  ))}
                </div>
              </Field>
            )}
            {mode === 'forward' && <p className={s.warn}>{t('tun.forwardWarn')}</p>}
            {mode === 'forward' ? (
              <p className={s.warn} role="note" data-real-ip="off">
                {t('tun.realIPOffForward')}
              </p>
            ) : (
              <p className={s.note} role="note" data-real-ip="on">
                {t('tun.realIPOn')}
              </p>
            )}
            {mode !== 'forward' && TRANSPORTS[p].length > 1 && (
              <Field label={p === 'kcptun' ? t('tun.kcpMode') : p === 'udp2raw' ? t('tun.rawMode') : t('tun.transport')}>
                <div className="seg seg--wrap" role="radiogroup" aria-label={t('tun.transport')}>
                  {TRANSPORTS[p].map((tr) => (
                    <button key={tr} type="button" role="radio" aria-checked={d.options.transport === tr} className="ltr" onClick={() => patchO({ transport: tr })}>
                      {tr}
                    </button>
                  ))}
                </div>
              </Field>
            )}
            {p === 'xray_reverse' && d.options.transport === 'none' && <p className={s.warn}>{t('tun.noneWarn')}</p>}
            {p === 'udp2raw' && <p className={s.warn}>{t('tun.udp2rawWarn')}</p>}
            {p === 'chisel' && d.options.transport === 'ws' && <p className={s.note}>{t('tun.chiselWsNote')}</p>}
            {p === 'ssh' && <p className={s.note}>{t('tun.sshNote')}</p>}
            {ctrlOn ? (
              <Field label={t('tun.control')} hint={t('tun.controlHint', { server: srvName(ctrlOn === 'exit' ? d.exit_node_id : d.entry_node_id) })} error={showErr('control')} optional>
                <input className="input ltr" dir="ltr" inputMode="numeric" value={d.control_port ? String(d.control_port) : ''} onChange={(e) => patch({ control_port: num(e.target.value) })} aria-invalid={!!errors.control} />
              </Field>
            ) : (
              <span className="field__hint">{t('tun.controlNone')}</span>
            )}

            <div className={u.fs}>
              <span className="field__label">{t('tun.ports')}</span>
              <span className="field__hint">{t('tun.fwdHint')}</span>
              <div className={s.fwds}>
                {d.forwards.map((f, i) => (
                  <div key={i} className={s.fwd}>
                    <div className={s.fwdRow}>
                      <label>
                        <small>{t('tun.fwd.listen')}</small>
                        <input className="input ltr" dir="ltr" inputMode="numeric" value={f.listen ? String(f.listen) : ''} onChange={(e) => setFwd(i, { listen: num(e.target.value), target_port: f.target_port && f.target_port !== f.listen ? f.target_port : num(e.target.value) })} aria-invalid={!!errors['f' + i]} />
                      </label>
                      <label className={s.fwdTarget}>
                        <small>{t('tun.fwd.target')}</small>
                        <input className="input ltr" dir="ltr" value={f.target} onChange={(e) => setFwd(i, { target: e.target.value })} placeholder="127.0.0.1" spellCheck={false} autoCapitalize="off" />
                      </label>
                      <label>
                        <small>{t('tun.fwd.targetPort')}</small>
                        <input className="input ltr" dir="ltr" inputMode="numeric" value={f.target_port ? String(f.target_port) : ''} onChange={(e) => setFwd(i, { target_port: num(e.target.value) })} />
                      </label>
                      <label className={s.fwdProto}>
                        <small>{t('tun.fwd.proto')}</small>
                        <div className="seg" role="radiogroup" aria-label={t('tun.fwd.proto')}>
                          {(['tcp', 'udp'] as const).map((l4) => (
                            <button key={l4} type="button" role="radio" aria-checked={f.proto === l4} disabled={!carries(p, d.options.transport, l4)} className="ltr" onClick={() => setFwd(i, { proto: l4 })}>
                              {l4.toUpperCase()}
                            </button>
                          ))}
                        </div>
                      </label>
                      <button type="button" className={`btn btn--icon btn--sm ${s.fwdDel}`} aria-label={t('tun.fwd.remove')} onClick={() => setD((v) => ({ ...v, forwards: v.forwards.filter((_, k) => k !== i) }))}>
                        <X size={15} />
                      </button>
                    </div>
                    {errors['f' + i] && <span className="field__error">{errors['f' + i]}</span>}
                  </div>
                ))}
                {autoFwds.map((f, i) => (
                  <div key={'a' + i} className={`${s.fwd} ${s.fwdAuto}`}>
                    <bdi dir="ltr">
                      {f.listen} → {f.target_port}/{f.proto}
                    </bdi>
                    <span>{t('tun.viaInbound', { name: tunnel?.inbounds.find((b) => b.id === f.inbound_id)?.remark ?? '' })}</span>
                  </div>
                ))}
                <button
                  type="button"
                  className={`btn btn--sm ${s.fwdAdd}`}
                  onClick={() => setD((v) => ({ ...v, forwards: [...v.forwards, { listen: 0, target: '127.0.0.1', target_port: 0, proto: carries(p, v.options.transport, 'tcp') ? 'tcp' : 'udp' }] }))}
                >
                  <Plus size={15} />
                  {t('tun.fwd.add')}
                </button>
              </div>
            </div>

            <details className={s.more}>
              <summary>{t('tun.more')}</summary>
              <div className={s.moreBody}>
                {usesSNI(p, d.options.transport, mode) && (
                  <Field label={t('tun.sni')} hint={t('tun.sniHint')} optional>
                    <input className="input ltr" dir="ltr" value={d.options.sni ?? ''} onChange={(e) => patchO({ sni: e.target.value })} placeholder="www.speedtest.net" spellCheck={false} autoCapitalize="off" />
                  </Field>
                )}
                {p === 'backhaul' && (
                  <div className={s.pair}>
                    <Field label={t('tun.pool')}>
                      <input className="input ltr" dir="ltr" inputMode="numeric" value={String(d.options.pool ?? 8)} onChange={(e) => patchO({ pool: Math.min(64, Math.max(1, num(e.target.value) || 1)) })} />
                    </Field>
                    {d.options.transport.endsWith('mux') && (
                      <Field label={t('tun.mux')}>
                        <input className="input ltr" dir="ltr" inputMode="numeric" value={String(d.options.mux_con ?? 8)} onChange={(e) => patchO({ mux_con: Math.min(64, Math.max(1, num(e.target.value) || 1)) })} />
                      </Field>
                    )}
                  </div>
                )}
                {(p === 'backhaul' || p === 'rathole') && (
                  <div className={u.switchRow}>
                    <span>
                      <strong className="ltr">{t('tun.nodelay')}</strong>
                    </span>
                    <Switch checked={d.options.nodelay !== false} onChange={(v) => patchO({ nodelay: v })} label={t('tun.nodelay')} />
                  </div>
                )}
                <p className={s.note}>{t('tun.secretsNote')}</p>
              </div>
            </details>
          </>
        )}

        {stepId === 'review' && (
          <dl className={s.review}>
            {(
              [
                [t('tun.name'), d.name.trim()],
                [t('tun.step.protocol'), `${protoLabel(p)} · ${mode === 'forward' ? 'forward' : d.options.transport}`],
                [t('tun.entry'), srvName(d.entry_node_id) + (d.entry_address ? ` (${d.entry_address})` : '')],
                [t('tun.exit'), srvName(d.exit_node_id) + (d.exit_address ? ` (${d.exit_address})` : '')],
                [t('tun.control'), ctrlOn ? (d.control_port ? String(d.control_port) : '—') : t('tun.controlNone')],
                [
                  t('tun.realIP'),
                  !realIPCapable(p, mode)
                    ? t('tun.realIPNo')
                    : tunnel?.real_ip && !tunnel.real_ip.ready && tunnel.real_ip.needs_update?.length
                      ? t('tun.realIPAfter', { names: tunnel.real_ip.needs_update.join(lang === 'fa' ? '، ' : ', ') })
                      : t('tun.realIPYes'),
                ],
                [t('tun.ports'), d.forwards.length + autoFwds.length ? [...d.forwards, ...autoFwds].map((f) => `${f.listen} → ${f.target && f.target !== '127.0.0.1' ? f.target + ':' : ''}${f.target_port}/${f.proto}`).join('  ') : t('tun.noPorts')],
              ] as [string, string][]
            ).map(([k, v]) => (
              <div key={k}>
                <dt>{k}</dt>
                <dd>
                  <bdi>{v}</bdi>
                </dd>
              </div>
            ))}
            {tunnel && (
              <div>
                <dt>{t('tun.health')}</dt>
                <dd>
                  {t(`tun.st.${tunnel.status.state}`)}
                  {tunnel.status.state === 'up' && (
                    <bdi dir="ltr">
                      {' '}
                      · {n(tunnel.status.latency_ms)} ms
                    </bdi>
                  )}
                </dd>
              </div>
            )}
          </dl>
        )}
      </div>
    </Sheet>
  );
}
