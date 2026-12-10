# Tunnels

A tunnel connects two servers (the main server or any node): clients connect to the entry server (for example a server in Iran) and traffic leaves from the exit server abroad. Websites see the exit server's IP.

## Requirements

- Both ends must be the main server or an enrolled node. Add the entry server first under **More → Nodes → Add node**; a node with no inbounds works.
- Nodes need the new agent; older agents show "needs agent update".
- Servers must reach GitHub to download the tunnel tools (or set `VEILON_TUNNEL_MIRROR` to a mirror). Open the tunnel and forwarded ports in your cloud firewall too.

## Protocols

| Protocol | Modes | Carries |
|---|---|---|
| Backhaul | tcp, tcpmux, ws, wsmux, wss, wssmux, udp | TCP (udp mode: UDP only) |
| Rathole | noise, tcp | TCP and UDP |
| GOST | relay over tls, mtls, wss, tcp, and plain forward | TCP and UDP |
| Xray reverse | reality, tls, none | TCP |

Tool versions are pinned and checked by sha256 (Backhaul v0.7.2, Rathole v0.5.0, GOST v3.3.3). Xray reverse uses the server's own Xray (VLESS reverse). GOST forward and Xray "none" are unencrypted.

## Create a tunnel

1. **More → Tunnels → New tunnel**.
2. Pick the protocol, the entry server and the exit server.
3. Add ports: entry port → target port on the exit server. Ports are locked per server like inbound ports.
4. The card shows status, latency and ports. "Up" means the panel really reached this tunnel's exit through it.

## Serve an inbound through a tunnel

In the inbound form, turn on **Serve through a tunnel** and pick the tunnel and entry port. The inbound runs on the exit server and user links use the entry server's address and port. Traffic and limits are counted as before.

## Real client IP

Inbounds served through a tunnel get their clients' real IP (PROXY protocol v2), so IP limits, the IP log and IP bans work for them as on a direct inbound. A banned IP is dropped on the entry server's tunnel port, where the client connects.

| Tunnel | Real IP |
| --- | --- |
| GOST relay (tls, mtls, wss, tcp) | yes (GOST's own PROXY protocol) |
| GOST forward | **no**: the exit port is public, so a forged header could get in; use relay to keep IP limits |
| Xray reverse (reality, tls, none) | yes |
| Backhaul tcp, tcpmux, wsmux, wssmux | yes (Backhaul's own `proxy_protocol` when every TCP port of the tunnel carries the real IP, otherwise Veilon's relay) |
| Backhaul ws, wss | yes (Veilon's relay on the entry server) |
| Rathole (noise, tcp) | yes (Veilon's relay on the entry server) |

- **Both ends must be updated.** Real IP turns on for a tunnel only when the agents on both its servers are on a version that supports it (the main server always does). Until then the tunnel works as before, and the tunnel and inbound forms name the servers that still need the update.
- On the exit server a real-IP inbound listens on `127.0.0.1` only, so it is **no longer reachable directly** on the exit server's public port; users connect through the entry server (their links already point there).
- Not covered: UDP (Hysteria 2, TUIC, WireGuard, the UDP side of any inbound), inbounds that run on sing-box, MTProto and AmneziaWG. For those, IP limits and the IP log stay off through the tunnel.
- The tunnel's own addresses (both servers, the main server and the nodes) are never counted in the IP log and never banned.

## Limits

- No per-tunnel traffic counter; user traffic is counted on the inbound.
- With GOST forward, and for UDP, sing-box, MTProto and AmneziaWG inbounds, the exit server sees the tunnel's address, so IP limits and the IP log are off for them (see Real client IP).
- A tunnel that serves inbounds cannot be deleted or moved to other servers.

API: see the Tunnels section in [api-v1](../api-v1.md).
