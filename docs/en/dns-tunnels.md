# DNS tunnels: dnstt, NoizDNS, Slipstream and VayDNS

A DNS tunnel hides the user's traffic inside ordinary DNS queries. The phone sends queries for names under a **tunnel domain** (such as `t.example.com`) to a normal public resolver (8.8.8.8, 1.1.1.1 or the network's own resolver); the resolver forwards them to the domain's name server, which is your Veilon server. This still works on many networks where everything except DNS is blocked. It is slow (tens to a few hundred KB/s, depending on the resolver), so it is a fallback, not a daily protocol.

| | Engine | Encryption | Notes |
|---|---|---|---|
| dnstt | dnstt server | Noise key | the classic DNS tunnel |
| NoizDNS | dnstt server | Noise key | a dnstt variant that is harder to fingerprint; the same server answers plain dnstt profiles too |
| Slipstream | Slipstream server | TLS (QUIC) | QUIC inside DNS; usually the fastest; the panel makes its certificate |
| VayDNS | VayDNS server | Noise key | can carry data in several record types (TXT, NULL, CNAME, A, AAAA, MX, NS, SRV, CAA) |

The engines are pinned releases that the panel downloads (checksum checked) the first time an inbound needs them: the dnstt and Slipstream servers v1.6.8 and VayDNS v0.2.8. DNS tunnels run on the **main server only**; they cannot be placed on nodes.

## How it works in Veilon

- **One port for all of them.** Every DNS tunnel inbound uses port 53 by default and they share it: Veilon's DNS router listens on the port (UDP and TCP) and hands each query to the tunnel server of its domain. Names that belong to no tunnel are refused, so the server is not an open resolver. Each DNS tunnel needs its **own domain**; a domain inside or above another tunnel's domain is refused.
- **Per-user login.** Inside the tunnel the client speaks SOCKS5 with the user's own username and password (they are in the user's link). Veilon checks that the user belongs to the inbound and hands the connection to Xray's bridge, so traffic is counted per user and routing rules (ad, torrent and adult filters, the user firewall) apply. Xray must be running.
- **Links.** Users get a `slipnet://` link for the SlipNet app. The link carries the tunnel domain, the resolvers, the public key (dnstt, NoizDNS, VayDNS), the VayDNS record type and the user's login.

## 1. Choose the names

You need a domain whose DNS you manage (Cloudflare or any other DNS host). Two names come from it:

- **Tunnel domain:** a subdomain that will be delegated to your server, e.g. `t.example.com`. Keep it short: every character leaves less room for data in each query.
- **NS host:** the name-server name the tunnel domain is delegated to, e.g. `ns.example.com`. It must be **outside** the tunnel domain. If you leave it empty, the panel uses `ns.` + the parent domain. Several tunnels can share one NS host.

## 2. Add the DNS records

At your DNS host, add (the inbound form shows these with the server's real IP and copy buttons):

| Type | Name | Value | Note |
|---|---|---|---|
| A | `ns.example.com` | your server's IPv4, e.g. `203.0.113.10` | **proxy off** |
| AAAA | `ns.example.com` | your server's IPv6 (only if it has one) | **proxy off** |
| NS | `t.example.com` | `ns.example.com` | |

**Cloudflare:** for the A and AAAA records set **Proxy status** to **DNS only** (grey cloud). With the orange cloud the NS host points at Cloudflare instead of your server and the tunnel never receives a query. In the Cloudflare dashboard, add the NS record with **Name** `t` (Cloudflare adds the rest of the domain) and **Name server** `ns.example.com`.

Also open **port 53 for UDP and TCP** in your cloud provider's firewall (for example the Lightsail or security-group firewall) and in any firewall on the server.

New records can take from a few minutes to a few hours to be seen everywhere.

**A second (third, ...) DNS tunnel:** give it another short subdomain of the same domain, such as `n.example.com`, `s.example.com` or `v.example.com`, and add **only one new NS record** for it pointing at the same NS host (`n.example.com` → `ns.example.com`). The NS host's A (and AAAA) record is shared by all tunnels and is not added again. The DNS records step marks a shared record as already added, and when the domain you typed is already used by another DNS inbound it suggests a free short subdomain.

## 3. Make the inbound

**Inbounds → New inbound → DNS tunnels → dnstt / NoizDNS / Slipstream / VayDNS.**

- **Port:** 53 unless you have a reason to change it (public resolvers only send queries to port 53).
- **Tunnel domain** and **NS host (optional):** as above.
- **Server key (Noise)** (dnstt, NoizDNS, VayDNS): leave empty and the panel makes one, or enter your own 64-digit hex private key. Changing the key changes every user's link.
- **Largest DNS response:** 1232 suits most resolvers; lower it if clients cannot connect.
- **Record type** (VayDNS): TXT holds the most data; try another type if the network's resolver blocks TXT.
- **Link resolvers:** the IPv4 resolvers the users' links start with (default `8.8.8.8:53, 1.1.1.1:53`, at most 16). IPv6 resolvers are not accepted (the SlipNet profile has no room for them).

The next step, **DNS records**, lists the records to add, shows who holds the DNS port on the server and has a **Check records** button. The check asks public resolvers for the A/AAAA records of the NS host and for the delegation of the tunnel domain (from the parent domain's own name servers), and after the inbound is saved, whether queries through public resolvers reach the server. Each line turns green or red with the reason: not found, has another value, Cloudflare proxy is on, parent domain not found, the router does not serve the domain, or queries did not arrive.

The same records, check and port state are in the Telegram bot on the inbound's screen.

## 4. The DNS port on the server

The port step shows one of these:

- **Free:** nothing listens there.
- **Held by the panel's DNS router:** another DNS tunnel already uses it; the new one is added to the router.
- **Only systemd-resolved's local listener (127.0.0.53):** common on Ubuntu. Veilon then listens on the server's own addresses instead of all addresses, so both work side by side. Switching the stub off is optional. The installer runs the panel as its own `veilon` user with a read-only `/etc`, so the panel cannot change systemd-resolved itself: it shows the command to run on the server instead, `sudo veilon dns-stub off` (undo: `sudo veilon dns-stub on`, state: `veilon dns-stub status`). A panel that runs as root shows a **Switch off the local listener** button that does the same. Either way Veilon writes a systemd-resolved drop-in (`/etc/systemd/resolved.conf.d/veilon-dns-tunnel.conf` with `DNSStubListener=no`), points `/etc/resolv.conf` at the server's real resolver list and restarts systemd-resolved. If the server cannot resolve names afterwards, everything is put back. To undo it by hand, delete that file, point `/etc/resolv.conf` back at `/run/systemd/resolve/stub-resolv.conf` and restart systemd-resolved.
- **Held by another program** (for example another DNS server): the first DNS tunnel on that port is refused until you stop that program.

## 5. Client: SlipNet

SlipNet is an Android app (with a command-line client for Linux, macOS and Windows) that speaks all four protocols and imports `slipnet://` links. Get it only from its official sources: the GitHub releases at https://github.com/anonvector/SlipNet/releases and its Telegram channel; copies on app stores are not official.

1. Install the APK (allow installing from your browser or file manager if Android asks).
2. Copy the user's `slipnet://` link from the panel (user page or subscription page).
3. In SlipNet: **+ → Import from URI**, paste the link, save.
4. Connect. If it does not connect, use SlipNet's DNS scanner to find resolvers that work on your network and pick one; lowering the response size in the panel can also help.

A dnstt profile also works on a NoizDNS inbound and the other way round, since the same server answers both.

## Limits

The panel shows these when you pick the protocol, on the review step, on the inbound card (the **Limits** button) and in the Telegram bot.

- **No IP limit, IP log or IP blocking:** the server never sees the user's IP (the resolver asks on the user's behalf), so these do not apply to DNS tunnel inbounds. Traffic counting, data caps, expiry and enabling or disabling users work as usual.
- **Speed limits do not apply** to DNS tunnels.
- **Clients:** the SlipNet app or its CLI only; Slipstream also works with `slipstream-client`.
- **Setup:** needs a domain with NS delegation, UDP port 53 open (TCP 53 too is best) and the Cloudflare proxy off for the NS host.
- **Port 53 and root:** the installer's service has `CAP_NET_BIND_SERVICE`, so the panel listens on port 53 without root. Switching off systemd-resolved's local listener needs root: `sudo veilon dns-stub off` on the server. Turning the stub back on while a DNS tunnel inbound holds port 53 on all addresses is refused safely (switch those inbounds off first).
- **Main server only**, not on nodes.
- **Slow by nature:** expect much lower speeds than other protocols; good for messaging and browsing when nothing else gets through.
