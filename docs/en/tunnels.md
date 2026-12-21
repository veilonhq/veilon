# Tunnels

A tunnel connects two servers (the main server or any node): clients connect to the entry server (for example a server in Iran) and traffic leaves from the exit server abroad. Websites see the exit server's IP.

## Requirements

- Both ends must be the main server or an enrolled node. Add the entry server first under **More → Nodes → Add node**; a node with no inbounds works.
- Nodes need the new agent; older agents show "needs agent update".
- Servers must reach GitHub to download the tunnel tools (or set `VEILON_TUNNEL_MIRROR` to a mirror). Open the tunnel and forwarded ports in your cloud firewall too (UDP for frp kcp, Hysteria 2, TUIC, kcptun and udp2raw udp; udp2raw faketcp needs the TCP port, icmp needs ICMP).
- The newer protocols (frp, Chisel, Hysteria 2, TUIC, kcptun, udp2raw, SSH) need the agent from this version on both nodes; an older agent shows "needs an update" and does not run them.
- udp2raw needs root and `iptables` on both servers. The traffic counter needs `nft` on the entry server.

## Protocols

| Protocol | Modes | Carries |
|---|---|---|
| Backhaul | tcp, tcpmux, ws, wsmux, wss, wssmux, udp | TCP (udp mode: UDP only) |
| Rathole | noise, tcp | TCP and UDP |
| GOST | relay over tls, mtls, wss, tcp, and plain forward | TCP and UDP |
| Xray reverse | reality, tls, none | TCP |
| frp | tcp, kcp, websocket (always TLS) | TCP and UDP |
| Chisel | tls, ws (SSH-encrypted inside) | TCP and UDP |
| Hysteria 2 | quic, salamander (obfuscated QUIC) | TCP and UDP |
| TUIC | quic (sing-box) | TCP and UDP |
| kcptun | fast3, fast2, fast, normal (GOST relay over KCP, AES) | TCP and UDP |
| udp2raw | faketcp, udp, icmp (GOST KCP inside udp2raw, AES) | TCP and UDP |
| SSH | ssh (built into Veilon, nothing to download) | TCP |

Tool versions are pinned and checked by sha256 (Backhaul v0.7.2, Rathole v0.5.0, GOST v3.3.3, frp v0.72.1, Chisel v1.13.1, Hysteria v2.14.1, sing-box v1.14.10, udp2raw 20261129.0). Xray reverse uses the server's own Xray (VLESS reverse). GOST forward and Xray "none" are unencrypted.

Which side listens: Backhaul, Rathole, Xray reverse and frp listen on the entry server and the exit dials in (handy when the exit cannot accept connections). GOST relay, Chisel, Hysteria 2, TUIC, kcptun, udp2raw and SSH listen on the exit server and the entry dials out.

Notes on the newer protocols:
- **frp**: the exit runs frpc and registers each port on the entry's frps; only this tunnel's ports may be opened there.
- **Chisel**: the exit's key fingerprint is pinned and each tunnel has its own user.
- **Hysteria 2 / TUIC**: QUIC over UDP; salamander hides the QUIC handshake. The exit only lets the tunnel reach its own targets.
- **kcptun**: KCP over UDP, good on lossy links; fast3 is the most aggressive mode.
- **udp2raw**: wraps the KCP stream as fake TCP, plain UDP or ICMP, for networks that throttle or block UDP.
- **SSH**: the exit runs an SSH server on the tunnel port that accepts only the entry's key and only opens the tunnel's own targets; the entry pins the exit's host key.

## Create a tunnel

1. **More → Tunnels → New tunnel**.
2. Pick the protocol, the entry server and the exit server.
3. Add ports: entry port → target port on the exit server. Ports are locked per server like inbound ports.
4. The card shows status, latency, ports and traffic. "Up" means the panel really reached this tunnel's exit through it.

**Restart:** in the tunnel's edit sheet, **Restart** starts both ends again (for example after a network problem on one of the servers). Open connections drop for a few seconds. Nodes need an agent from this version; an older agent ignores it. Also in the Telegram bot.

## Traffic counter

Each tunnel counts what it carries, per port, on its entry server: **upload** is what clients send in, **download** what goes back to them. The card shows the totals, and the tunnel's detail shows a chart (per hour for the last 1-2 days, per day up to 31 days, in the panel's timezone) and each port's share.

- Counted in the kernel with nftables (`table inet veilon_tunnels`), below every tool, so it works the same for every protocol and does not touch the traffic itself. The counts are IP packet bytes, headers included, so they run about 0.2-1% above the payload.
- It needs `nft` on the entry server and an agent from this version; without them the tunnel works and the counter stays at zero.
- Deleting a tunnel deletes its counts. User traffic is still counted on the inbound, separately.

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
| frp (tcp, kcp, websocket) | yes (frp's own PROXY protocol) |
| Chisel, Hysteria 2, TUIC | yes (Veilon's relay on the entry server) |
| kcptun, udp2raw | yes (GOST's own PROXY protocol) |
| SSH | yes (the PROXY header goes first in each SSH channel) |

- **Both ends must be updated.** Real IP turns on for a tunnel only when the agents on both its servers are on a version that supports it (the main server always does). Until then the tunnel works as before, and the tunnel and inbound forms name the servers that still need the update.
- On the exit server a real-IP inbound listens on `127.0.0.1` only, so it is **no longer reachable directly** on the exit server's public port; users connect through the entry server (their links already point there).
- Not covered: UDP (Hysteria 2, TUIC, WireGuard, the UDP side of any inbound), inbounds that run on sing-box, MTProto and AmneziaWG. For those, IP limits and the IP log stay off through the tunnel.
- The tunnel's own addresses (both servers, the main server and the nodes) are never counted in the IP log and never banned.

## Limits

- The traffic counter counts on the entry server only, per port; it does not split by user (user traffic is counted on the inbound).
- On Hysteria 2, adding, editing or removing TCP ports (an inbound served through the tunnel included) does not restart the tunnel: Veilon carries those ports itself through the Hysteria client's SOCKS5 and lets only the tunnel's own targets through on the exit server. So the first connection after the change works, and open connections on other ports stay up.
- Changes that restart both ends (protocol, transport, servers, UDP ports, Restart, and any port change on other protocols) can make QUIC and KCP tunnels (Hysteria 2, TUIC, frp kcp, kcptun, udp2raw) take a few seconds to carry traffic again.
- With GOST forward, and for UDP, sing-box, MTProto and AmneziaWG inbounds, the exit server sees the tunnel's address, so IP limits and the IP log are off for them (see Real client IP).
- A tunnel that serves inbounds cannot be deleted or moved to other servers.

API: see the Tunnels section in [api-v1](../api-v1.md).
