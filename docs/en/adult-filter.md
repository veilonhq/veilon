# Adult content filter

Block adult sites for every user, for a group or for one user. The list is the `category-porn` category of `geosite.dat` (the same file `veilon geo update` refreshes); Veilon keeps no list of its own and records nothing about the sites users open.

## Three levels

| Where | Options |
| --- | --- |
| **Settings → Blocking → Adult content filter** | On / off for every user (off by default) |
| **Groups → edit group** | Inherit / On / Off for the group's members |
| **Users → edit → Access** | Inherit / On / Off for this user |

The user's own setting wins, then the group's, then the panel-wide one. "Inherit" leaves the decision to the level above. For example, with the panel-wide switch on and a group set to off, that group's members are not filtered, except a member who is set to on.

Users with the filter on carry an **Adult filter** badge in the user list, and a group set to on shows the same chip on its card. In the Telegram bot: **Panel settings → 🔞 Adult filter** (panel-wide and groups) and **Edit user → 🔞 Adult**.

Changing the panel-wide switch (and ad or torrent blocking) applies at once on the main server and every node.

## Where it applies

- **Xray inbounds** (main server and nodes): a `geosite:category-porn` → blackhole routing rule for the users it applies to. Inbounds that have such users get sniffing (HTTP, TLS and QUIC), so connections made to a bare IP are still matched by the site's name. If you turned sniffing off yourself, the filter turns it on for routing only (routeOnly), so the destination is not changed; your own sniffing settings are kept, only HTTP, TLS and QUIC are added.
- **sing-box inbounds** (TUIC, ShadowTLS, AnyTLS, NaiveProxy): the same category as an inline rule-set, with a sniff and a reject for the same users.
- **WireGuard and AmneziaWG**: these have no domain routing on the server, so the configs of users with the filter get Cloudflare's family DNS (`1.1.1.3` and `1.0.0.3`). **This is DNS-only and can be bypassed**: a user who sets another DNS (or the browser's own encrypted DNS) gets around it. Users need to fetch their config or subscription again to get the new DNS. (WireGuard running on Xray also gets the Xray rule.)
- **MTProto** is not covered.

## Notes

- Without `geosite.dat`, or when it has no `category-porn`, nothing is blocked and the panel log says "adult content filter: ..." with the fix (`veilon geo update`).
- Nodes use their own `geosite.dat`; no new node agent is needed.
- Saving restarts the cores briefly, so users may be disconnected for a moment.
- No list is complete: new sites or mirrors may stay open until `geosite.dat` is updated.

## API

- `PATCH /settings` with `{"adult_block": true|false}`
- `POST /groups` and `PATCH /groups/{id}` with `"adult_filter": "inherit"|"on"|"off"`
- `POST /users` and `PATCH /users/{id}` with `"adult_filter": "inherit"|"on"|"off"`

Any other value answers `400 validation_error`. See [api-v1](../api-v1.md#adult-content-filter).
