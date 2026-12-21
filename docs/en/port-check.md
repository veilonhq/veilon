# Port check

In the inbound form (web, the connection step) the **Check port** button tells you, before you save, whether the port you picked can be used: is it free on the server for the inbound's transports (TCP, UDP or both), and can it be reached from the internet. The Telegram bot has the same check on the inbound screen and on the wizard's review screen ("🔎 Check port").

The result is one line in colour plus details and hints:

| Colour | Status | Meaning |
|---|---|---|
| green | open | free on the server and reached from outside on every transport the inbound uses |
| yellow | partial | free; one transport reached from outside, the other could not be verified |
| yellow | only local | free on the server; nothing could test it from outside |
| red | in use | another inbound, a tunnel, the panel itself, a node's agent port or another program holds the port |
| red | not reachable | free on the server, but the test from outside did not reach it |

## What is checked

1. **On the server.** The same conflict check as saving (reserved panel ports, other inbounds on the same server, tunnels, node agent ports), then the sockets on the port. When another program listens there, its name is shown if the panel can see it (the panel runs as its own user without root, so other users' programs show as "unknown"). When you edit an inbound, its own port is fine.
2. **From outside, TCP and UDP.** While the port is free, the panel listens on it for a few seconds only (at most 25 s) and then closes it. Two probers can reach it:
   - **A node** (when you have nodes with a current agent): up to two nodes connect to the main server's public address and prove it with a random token, over TCP and UDP. This is the most reliable test of the provider's firewall.
   - **Your browser** (web panel only, TCP only): the browser opens the port on the same address and scheme you use for the panel (an HTTPS panel tries HTTPS, so the browser does not block it). The panel counts it when the request or a connection from your IP arrives.
3. **DNS tunnels (dnstt, NoizDNS, Slipstream, VayDNS): an end-to-end UDP 53 test.** With the tunnel domain filled in and port 53, the panel answers a random name under the tunnel domain for a few seconds (its DNS router, or a temporary one when none runs yet) and asks the public resolvers 8.8.8.8 and 1.1.1.1 for it. A resolver that returns the answer proves that the NS delegation works and that UDP 53 is open from the internet. The records are checked at the same time, so the result tells apart: **open** (delegation and UDP 53 work), **TCP only** (a resolver got the answer only after falling back to TCP: UDP 53 is blocked while TCP 53 is open; DNS tunnels need UDP 53), **records wrong** (fix the records from the DNS step, or wait for them to spread), **blocked** (records right, but no query reached the server: open UDP 53 in the firewall), **answers lost** (queries arrived, answers did not get back). systemd-resolved's local stub on 127.0.0.53 does not count as busy; when systemd-resolved holds port 53 on every address the hint shows `sudo veilon dns-stub off`.

## What it cannot tell you

- **UDP without a node.** A browser cannot send UDP, so for UDP protocols (Hysteria, TUIC, WireGuard, AmneziaWG, ShadowQUIC, Hysteria v1, HTTP/3) only a node can test it. Without one the result stays "only local" with a note. DNS tunnels are the exception (public resolvers test them).
- **The inbound's own port.** When you edit an inbound and keep its port, the port is held by the running inbound, so no test listener opens there: a node's TCP connection counts, UDP stays unverified.
- **Your browser's view.** The browser test runs from your own network. If it fails, the server's firewall may be closed, or your own network (ISP, filtering) may block that port: the hint says so. A node is a better judge.
- **Blocking on the users' networks.** The test shows the port is open from the node, your browser or the resolvers, not that every user's ISP lets it through.
- **Inbounds only on nodes or behind a tunnel.** For an inbound that runs only on nodes, only the conflict check runs (nothing listens on the node for the test); for an inbound reached through a tunnel, use the tunnel's entry port.
- **Ports below 1024** need the `CAP_NET_BIND_SERVICE` capability the installer gives the panel; without it only the local check runs.

## Safety

The check never connects to another host: it only looks at the panel's own server, and the nodes only dial the main server's own address (server address setting, panel domain or detected public IP). It needs the inbounds permission, at most 10 checks per admin per minute and 4 open test listeners at once. A test listener only answers the probe and is closed after the check (25 s at most), even when the browser never comes back.

## Hints

- **Open the port in the provider's firewall** (security group, cloud firewall), and in ufw if it is active: `sudo ufw allow <port>/tcp` (or `/udp`, or both).
- **In use:** pick another port or stop the program that holds it.

API: `POST /inbounds/port-check` and `GET /inbounds/port-check?id=…`, see [api-v1](../api-v1.md). Nodes need the v0.3.20 agent (`portprobe` capability) to probe; update them from the Nodes page.
