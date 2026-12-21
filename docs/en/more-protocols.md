# Mieru, TrustTunnel, ShadowQUIC and Hysteria v1

Four more protocols for the main server. Each one runs with its own engine and hands every authenticated connection to Xray's loopback bridge with the user's identity, so traffic is counted per user, routing rules (ad, torrent and adult filters, the user firewall) apply, and the IP log, IP limit and blocked IPs work like on the Xray protocols. These inbounds therefore need Xray running. They cannot be placed on nodes; when you have nodes the inbound form says so.

| | Engine | Transport | Certificate | Links |
|---|---|---|---|---|
| Mieru | mihomo | TCP | none | `mierus://`, Clash |
| TrustTunnel | TrustTunnel endpoint | HTTP/2 (TCP) and/or HTTP/3 (UDP) | panel certificate or the automatic self-signed one | `tt://`, Clash |
| ShadowQUIC | mihomo | QUIC (UDP) | none (borrows a real site's handshake) | Clash only |
| Hysteria v1 | sing-box | QUIC (UDP) | panel certificate or the automatic self-signed one | `hysteria://`, sing-box, Clash |

The engines are pinned releases that the panel downloads (checksum checked) the first time an inbound needs them: mihomo v1.19.35 and the TrustTunnel endpoint v1.3.1.

## Mieru

**Inbounds → New inbound → Mieru.** Encrypted TCP traffic that looks random, with no TLS fingerprint.

- **Multiplexing:** what clients are told to use (`off`, `low` (default), `middle`, `high`). Higher means fewer connections to the server.
- Mieru runs over **TCP only** in Veilon. UDP inside the tunnel (DNS, games) still works.

Clients: the mieru client and apps that import `mierus://` links, and Clash (mihomo).

## TrustTunnel

**Inbounds → New inbound → TrustTunnel.** A tunnel over HTTP/2 or HTTP/3 that looks like a normal HTTPS website.

- **HTTP version:** `HTTP/2 (TCP)`, `HTTP/3 (UDP)` or `Both` (default). With both, open the port for TCP and UDP. Links use HTTP/2 unless only HTTP/3 is served.
- **Certificate:** pick one from **Certificates**, or leave it on the automatic self-signed one. The `tt://` link carries a self-signed certificate, so the TrustTunnel apps trust it without turning verification off. A self-signed certificate made by an older Veilon version cannot be used (the apps refuse it); leave the certificate on automatic and a new one is made.
- **SNI:** the name clients send; the server only answers this name.

Users get a `tt://` link for the TrustTunnel apps, and the Clash subscription.

**Limits:** per-user **speed limits do not apply** to TrustTunnel. Over HTTP/3, a connection's traffic can be counted when the connection closes rather than while it is open; the total is still exact.

## ShadowQUIC

**Inbounds → New inbound → ShadowQUIC.** QUIC that borrows the handshake of a real HTTP/3 website; the users' logins hide inside it, so it needs no certificate.

- **Handshake site (HTTP/3):** a real site that serves HTTP/3 (default `www.cloudflare.com`, port 443). Clients use its name as SNI. Pick a large site that is reachable where your users are.
- **Congestion control:** `bbr` (default), `cubic` or `new_reno`.

There is no standard share link; only Clash (mihomo) clients support ShadowQUIC, from the Clash subscription.

## Hysteria v1

**Inbounds → New inbound → Hysteria v1.** The first version of Hysteria, for clients that do not speak Hysteria 2.

- **Upload / download speed (Mbps):** Hysteria v1 needs real values (1-100000, default 100 each).
- **obfs password (optional):** `xplus` obfuscation; empty means none.
- **Certificate:** pick one from **Certificates**, or leave it on the automatic self-signed one (links then pin it).

Links: `hysteria://`, plus sing-box and Clash. Prefer Hysteria 2 for new users.

## Notes

- **Self-signed certificates:** new automatic self-signed certificates are marked as their own CA so the TrustTunnel apps accept them. Links of the other protocols still pin the certificate or skip verification, so their clients are not affected. Existing certificates are not changed.
- **Listen address:** an empty listen address means all IPv4 addresses for TrustTunnel (`0.0.0.0`); set `::` to listen on IPv6 too. Mieru and ShadowQUIC listen on IPv4 and IPv6.
- **Mieru over UDP** is not offered yet (it needs a newer mihomo).

## Limits at a glance

The panel shows these when you pick the protocol, on the review step, on the inbound card (the **Limits** button) and in the Telegram bot.

| Protocol | Limit |
|---|---|
| TrustTunnel | per-user speed limits do not apply; over HTTP/3 traffic is counted when the connection closes, so data limits may react late; IPv4 only unless the listen address is `::` |
| Mieru | TCP only for now; UDP later |
| ShadowQUIC | no share link; Clash subscription only |
| Hysteria v1, Mieru, ShadowQUIC, TrustTunnel | main server only, not on nodes |
