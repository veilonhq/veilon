// Inbound port check (POST /inbounds/port-check): shapes and the small
// pure helpers the wizard's "Check port" box uses.

export type PortCheckStatus = 'open' | 'partial' | 'local_only' | 'pending' | 'busy' | 'blocked';
export type ExtState = 'open' | 'closed' | 'untested' | 'pending' | '';

export interface PortCheckHolder {
  proto: string;
  address: string;
  process?: string;
}

export interface PortCheckResult {
  port: number;
  protocol: string;
  tcp: boolean;
  udp: boolean;
  status: PortCheckStatus;
  local: {
    state: string;
    other?: string;
    server?: string;
    node_name?: string;
    process?: string;
    proto?: string;
    holders: PortCheckHolder[];
    detail?: string;
  };
  external: {
    tcp: ExtState;
    udp: ExtState;
    methods: string[];
    nodes: { name: string; tcp?: ExtState; udp?: ExtState; error?: string }[];
    browser?: 'pending' | 'reached' | 'not_reached';
    host?: string;
  };
  dns?: {
    domain: string;
    ns_host: string;
    result: string;
    records_ok: boolean;
    records: { id: string; ok: boolean; note?: string }[];
    resolvers: { resolver: string; ok: boolean; note?: string; detail?: string }[];
    arrived: number;
    arrived_udp?: number;
    arrived_tcp?: number;
    error?: string;
  };
  probe?: { id: string; token: string; port: number; path: string; expires_in: number };
  hints: string[];
}

/** The colour of the result: green, yellow or red. */
export function portCheckTone(status: PortCheckStatus): 'good' | 'warn' | 'bad' {
  if (status === 'open') return 'good';
  if (status === 'busy' || status === 'blocked') return 'bad';
  return 'warn';
}

/**
 * The URL the browser fetches for the probe: the same scheme and host the
 * admin reaches the panel on (an HTTPS panel must fetch HTTPS: browsers
 * block http:// from an https:// page), on the checked port.
 */
export function probeUrl(loc: { protocol: string; hostname: string }, probe: { port: number; path: string }): string {
  const scheme = loc.protocol === 'https:' ? 'https:' : 'http:';
  return `${scheme}//${loc.hostname}:${probe.port}${probe.path}`;
}

/** The ufw command that opens the port for the transports the inbound uses. */
export function ufwCommand(port: number, tcp: boolean, udp: boolean): string {
  if (tcp && udp) return `sudo ufw allow ${port}`;
  return `sudo ufw allow ${port}/${udp ? 'udp' : 'tcp'}`;
}

/** Hints shown with a command to copy. */
export const HINT_COMMANDS = new Set(['ufw', 'dns_stub', 'dns_stub_ok']);
