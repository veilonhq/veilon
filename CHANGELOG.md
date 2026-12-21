# Changelog

Each release's notes, Persian first. Older releases: https://github.com/veilonhq/veilon/releases

## v0.3.21 (2026-12-22)

### فارسی

- **بررسی بروزرسانی با سقف درخواست GitHub:** وقتی API گیت هاب سقف درخواست را پر شده اعلام کند (403 یا 429، مثلا روی IP مشترک)، پنل جدیدترین نسخه را از تغییر مسیر `releases/latest` می خواند و فایل ها و `checksums.txt` را از `releases/download/<tag>/` می گیرد؛ این راه از سهمیه API کم نمی کند. همین برای بروزرسانی پنل از داخل پنل و بروزرسانی ایجنت نودها کار می کند. در این حالت یادداشت های نسخه نشان داده نمی شوند و پنل این را با لینک صفحه نسخه می گوید. `VEILON_UPDATE_API` رعایت می شود و `VEILON_UPDATE_WEB` نشانی جایگزین را تعیین می کند.
- آخرین پاسخ سالم بررسی بروزرسانی ذخیره می شود، پس خطای بررسی یا راه اندازی دوباره پنل نسخه تازه ای را که پیدا شده بود پنهان نمی کند و صفحه بروزرسانی آن را کنار پیام خطا نشان می دهد.
- نسخه های توسعه مثل `v0.3.20-dev` حالا از نسخه منتشر شده همان شماره قدیمی تر شمرده می شوند، پس پنل بروزرسانی به `v0.3.20` را پیشنهاد می کند و به جای «آخرین نسخه» چیزی نمی گوید.

### English

- **Update checks under GitHub's request limit:** when the GitHub API answers with its rate limit (403 or 429, e.g. on a shared IP), the panel reads the newest tag from the `releases/latest` redirect and takes the files and `checksums.txt` from `releases/download/<tag>/`, which does not use API quota. This covers the in-panel update and node agent updates. Release notes are not shown then; the panel says so and links the release page. `VEILON_UPDATE_API` is respected and `VEILON_UPDATE_WEB` sets the fallback base.
- The last good update check is kept, so a failed check or a panel restart no longer hides a newer release that was already found; the update page shows it next to the error.
- Development builds like `v0.3.20-dev` now count as older than the release with the same number, so the panel offers `v0.3.20` instead of saying it is on the latest version.

## v0.3.20 (2026-12-21)

### فارسی

- **چهار پروتکل تازه روی سرور اصلی:** Mieru (روی TCP، با mihomo)، TrustTunnel (با سرور رسمی TrustTunnel نسخه 1.3.1، روی HTTP/2، HTTP/3 یا هر دو، لینک `tt://` برای برنامه های TrustTunnel)، ShadowQUIC (QUIC با دست دهی یک سایت واقعی HTTP/3، بدون گواهی، فقط اشتراک Clash) و Hysteria v1 (با sing-box، لینک `hysteria://`). ترافیک هر کاربر از پل Xray می گذرد، پس شمارش ترافیک، قانون های مسیریابی، گزارش IP، محدودیت IP و IP های مسدود مثل بقیه کار می کنند. در فرم وب و ربات تلگرام. [راهنما](docs/fa/more-protocols.md)
- موتور های تازه (mihomo v1.19.35 و سرور TrustTunnel v1.3.1) اولین بار که لازم شوند با بررسی checksum دانلود می شوند.
- گواهی های خود امضای خودکار تازه به عنوان CA خودشان ساخته می شوند تا برنامه های TrustTunnel آن ها را بپذیرند؛ لینک پروتکل های دیگر تغییری نمی کند و گواهی های موجود دست نمی خورند.
- محدودیت ها: محدودیت سرعت کاربر روی TrustTunnel اعمال نمی شود؛ Mieru فعلا فقط TCP است.
- تغییری در پایگاه داده نیست (فیلد های تازه `multiplexing` و `upstream` در تنظیمات ورودی).
- **تونل های DNS روی سرور اصلی:** dnstt، NoizDNS، Slipstream و VayDNS برای شبکه هایی که جز DNS همه چیز بسته است. همه روی پورت 53 با یک روتر DNS در پنل که هر پرسش را به تونل دامنه خودش می دهد (نام های دیگر رد می شوند). فرم ورودی (وب و ربات تلگرام) دامنه تونل و میزبان NS را می گیرد و در گام «رکورد های DNS» رکورد های لازم را با دکمه کپی نشان می دهد: A و AAAA میزبان NS با پروکسی کلادفلر خاموش، و NS دامنه تونل؛ با بررسی زنده سبز و قرمز، وضعیت پورت 53 و دکمه خاموش کردن شنونده محلی systemd-resolved (با برگشت خودکار اگر نام یابی سرور از کار بیفتد). کلید Noise را پنل می سازد. کاربران لینک `slipnet://` برای اپ SlipNet می گیرند و با نام کاربری و رمز خود وصل می شوند، پس مصرف هر کاربر جدا شمرده می شود. [راهنما](docs/fa/dns-tunnels.md)
- موتور های تازه (سرور های dnstt و Slipstream نسخه 1.6.8 و VayDNS نسخه 0.2.8) اولین بار که لازم شوند با بررسی checksum دانلود می شوند.
- محدودیت ها: سرور IP کاربر را نمی بیند، پس محدودیت IP، لاگ IP، مسدود کردن IP و محدودیت سرعت روی تونل های DNS اعمال نمی شوند؛ پنل خودش روی پورت 53 گوش می دهد (root لازم نیست) و خاموش کردن شنونده محلی systemd-resolved با `sudo veilon dns-stub off` روی سرور است؛ ریزالور های لینک فقط IPv4.
- **چند تونل DNS روی یک دامنه:** گام «رکورد های DNS» (وب و ربات) می گوید رکورد ها را دقیقا در DNS کدام دامنه بسازید و آن ها را شماره می زند؛ رکورد A میزبان NS که برای تونل DNS دیگری ساخته شده «از قبل ساخته شده؛ دوباره لازم نیست» نشان داده می شود. اگر دامنه تونل را ورودی DNS دیگری دارد، پنل یک زیر دامنه کوتاه آزاد (t، n، s، v ...) پیشنهاد می کند و می گوید زیر دامنه تازه فقط یک رکورد NS جدا به همان میزبان NS می خواهد.
- **خاموش کردن شنونده محلی systemd-resolved روی سرور واقعی:** پنل نصب شده با کاربر `veilon` و `/etc` فقط خواندنی اجرا می شود و دکمه خاموش کردن شنونده خطای read-only می داد. حالا پنل دستور `sudo veilon dns-stub off` (و `on` برای برگرداندن) را با دکمه کپی نشان می دهد و API کد `409 needs_root` می دهد؛ دستور تازه `veilon dns-stub off|on|status`. برگرداندن شنونده اگر نام یابی سرور از کار بیفتد، آن را دوباره خاموش می کند.
- **محدودیت های هر پروتکل تازه در پنل:** هنگام انتخاب پروتکل، در گام بازبینی، روی کارت ورودی (دکمه «محدودیت ها») و در ربات تلگرام، محدودیت های TrustTunnel، Mieru، ShadowQUIC، Hysteria v1 و تونل های DNS کوتاه و روشن نوشته می شوند.
- API تازه: `/dns-tunnel/records`، `/dns-tunnel/check`، `/dns-tunnel/port` و `/dns-tunnel/stub`. تغییری در پایگاه داده نیست (فیلد های تازه `domain`، `ns_host`، `record_type` و `resolvers` در تنظیمات ورودی).
- **به روز رسانی هسته ها:** sing-box نسخه 1.14.10 (برای TUIC، ShadowTLS، AnyTLS، Naive، Hysteria v1 و تونل TUIC)، Hysteria نسخه 2.14.1، frp نسخه 0.72.1 و Chisel نسخه 1.13.1 (اولین نسخه پایدار 1.13) برای تونل ها؛ همه با sha256 بررسی می شوند. sing-box ای که پنل خودش دانلود کرده بود هنگام به روز رسانی Veilon با نسخه تازه جایگزین می شود (مگر `VEILON_SINGBOX_VERSION=latest` یا فایل اجرایی جدا).
- **رابط وب:** کادر «محدودیت های این پروتکل» در گام انتخاب پروتکل دیگر به کارت ها نمی چسبد؛ کارت های dnstt، NoizDNS، Slipstream و VayDNS به جای کلید خام ترجمه توضیح کوتاه دارند؛ متن محدودیت پورت 53 درست شد (پنل خودش روی پورت 53 گوش می دهد، root لازم نیست؛ خاموش کردن شنونده محلی با `sudo veilon dns-stub off`). شناسه این محدودیت در API از `needs_root` به `port53` تغییر کرد.
- **بررسی پورت:** دکمه «بررسی پورت» در فرم ورودی وب (کنار پورت) و در ربات تلگرام (صفحه ورودی و بازبینی سازنده ورودی) می گوید پورت قابل استفاده است یا نه. روی سرور: تداخل با ورودی ها، تونل ها و پورت های پنل، و برنامه دیگری که پورت را گرفته (با نام اگر پنل بتواند ببیند). از بیرون: پنل چند ثانیه روی پورت آزاد گوش می دهد و نودهایی با ایجنت تازه (TCP و UDP) و مرورگر شما (فقط TCP) آن را با یک توکن تصادفی امتحان می کنند؛ شنونده همیشه بسته می شود. برای تونل های DNS آزمایش کامل UDP 53: پنل به یک نام تصادفی زیر دامنه تونل پاسخ می دهد و 8.8.8.8 و 1.1.1.1 پرسیده می شوند، پس نتیجه می گوید واگذاری و UDP 53 کار می کنند، فقط TCP 53 باز است، رکوردها نادرست اند یا پورت بسته است. نتیجه سبز، زرد یا قرمز با راهنما (فایروال ارائه دهنده، دستور ufw، `sudo veilon dns-stub off`). UDP بدون نود قابل آزمایش نیست و این صریح گفته می شود. API تازه `POST /inbounds/port-check`؛ قابلیت ایجنت نود `portprobe`. [راهنما](docs/fa/port-check.md)

### English

- **Four new protocols on the main server:** Mieru (TCP, with mihomo), TrustTunnel (with the official TrustTunnel endpoint 1.3.1, over HTTP/2, HTTP/3 or both, `tt://` links for the TrustTunnel apps), ShadowQUIC (QUIC that borrows a real HTTP/3 site's handshake, no certificate, Clash subscription only) and Hysteria v1 (with sing-box, `hysteria://` links). Each user's traffic goes through Xray's bridge, so traffic counting, routing rules, the IP log, IP limits and blocked IPs work like on the others. In the web form and the Telegram bot. [Guide](docs/en/more-protocols.md)
- The new engines (mihomo v1.19.35 and the TrustTunnel endpoint v1.3.1) are downloaded with a checksum check the first time they are needed.
- New automatic self-signed certificates are made as their own CA so the TrustTunnel apps accept them; other protocols' links are unchanged and existing certificates are left alone.
- Limits: per-user speed limits do not apply to TrustTunnel; Mieru is TCP only for now.
- No database change (new inbound settings fields `multiplexing` and `upstream`).
- **DNS tunnels on the main server:** dnstt, NoizDNS, Slipstream and VayDNS for networks where everything but DNS is blocked. All of them share port 53 through one DNS router in the panel that hands each query to the tunnel of its domain (other names are refused). The inbound form (web and Telegram bot) takes the tunnel domain and the NS host, and its "DNS records" step lists the records to add with copy buttons: A and AAAA for the NS host with the Cloudflare proxy off, and NS for the tunnel domain; with a live green/red check, the state of port 53 and a button that switches off systemd-resolved's local listener (put back automatically if the server stops resolving names). The panel makes the Noise key. Users get a `slipnet://` link for the SlipNet app and sign in with their own username and password, so each user's usage is counted. [Guide](docs/en/dns-tunnels.md)
- The new engines (the dnstt and Slipstream servers v1.6.8 and VayDNS v0.2.8) are downloaded with a checksum check the first time they are needed.
- Limits: the server never sees the user's IP, so IP limits, the IP log, IP blocking and speed limits do not apply to DNS tunnels; the panel listens on port 53 itself (no root needed) and switching off systemd-resolved's local stub is `sudo veilon dns-stub off` on the server; link resolvers are IPv4 only.
- **Several DNS tunnels on one domain:** the DNS records step (web and bot) says exactly in which domain's DNS to add the records and numbers them; an NS host A record already added for another DNS tunnel is shown as "already added; not needed again". When another DNS inbound already uses the tunnel domain, the panel suggests a free short subdomain (t, n, s, v, ...) and says the new subdomain needs only its own NS record pointing at the same NS host.
- **Switching off systemd-resolved's stub on a real server:** an installed panel runs as the `veilon` user with a read-only `/etc`, so the switch-off button failed with a read-only error. The panel now shows `sudo veilon dns-stub off` (and `on` to undo) with a copy button and the API answers `409 needs_root`; new command `veilon dns-stub off|on|status`. Turning the stub back on switches it off again if the server stops resolving names.
- **Each new protocol's limits in the panel:** when you pick the protocol, on the review step, on the inbound card (the "Limits" button) and in the Telegram bot, the limits of TrustTunnel, Mieru, ShadowQUIC, Hysteria v1 and the DNS tunnels are listed in short, plain words.
- New API: `/dns-tunnel/records`, `/dns-tunnel/check`, `/dns-tunnel/port` and `/dns-tunnel/stub`. No database change (new inbound settings fields `domain`, `ns_host`, `record_type` and `resolvers`).
- **Core updates:** sing-box 1.14.10 (TUIC, ShadowTLS, AnyTLS, Naive, Hysteria v1 and the TUIC tunnel), Hysteria 2.14.1, frp 0.72.1 and Chisel 1.13.1 (the first stable 1.13) for tunnels; all sha256 checked. A sing-box the panel downloaded itself is replaced by the new release when Veilon is updated (not with `VEILON_SINGBOX_VERSION=latest` or your own binary).
- **Web UI:** the "Limits of this protocol" box on the protocol step no longer sits right against the cards; the dnstt, NoizDNS, Slipstream and VayDNS cards show a short description instead of a raw translation key; the port 53 limit text is corrected (the panel listens on port 53 itself, no root needed; switching off the local stub is `sudo veilon dns-stub off`). That limit's API id changed from `needs_root` to `port53`.
- **Port check:** a "Check port" button in the web inbound form (next to the port) and in the Telegram bot (inbound screen and the wizard's review) tells whether the port can be used. On the server: conflicts with inbounds, tunnels and the panel's ports, and another program holding the port (named when the panel can see it). From outside: the panel listens on the free port for a few seconds and nodes with a current agent (TCP and UDP) and your browser (TCP only) reach it with a random token; the listener is always closed. For DNS tunnels an end-to-end UDP 53 test: the panel answers a random name under the tunnel domain and 8.8.8.8 and 1.1.1.1 are asked, so the result says whether the delegation and UDP 53 work, only TCP 53 gets through, the records are wrong or the port is blocked. Green, yellow or red with hints (provider firewall, the ufw command, `sudo veilon dns-stub off`). UDP cannot be verified without a node, and the result says so. New API `POST /inbounds/port-check`; node agent capability `portprobe`. [Guide](docs/en/port-check.md)

## v0.3.19 (2026-12-12)

### فارسی

- **مصرف کل کاربران دیگر کم نمی شود**: عدد «مصرف کل کاربران» (داشبورد، ربات تلگرام و `GET /system/stats`) حالا مصرف همه دوره است: مصرف کاربران فعلی به اضافه مصرف کاربرانی که حذف شده اند و مصرفی که صفر شده است (صفر کردن دستی، گروهی یا دوره ای). قبلا با حذف یا صفر کردن یک کاربر این عدد پایین می آمد. مصرف حذف شده جدا برای هر ادمین مالک نگه داشته می شود. مصرفی که پیش از این نسخه حذف شده قابل بازگشت نیست.
- **حذف نود با یک بار زدن**: حذف نود دیگر منتظر جواب نود نمی ماند (قبلا تا چند ثانیه بدون هیچ نشانه ای طول می کشید و به نظر می رسید کار نکرده، پس دوباره زده می شد). نود بلافاصله حذف می شود و ایجنت آن در پس زمینه خاموش می شود؛ دکمه حذف تا پایان کار «در حال حذف…» نشان می دهد. همگام سازی ای که هم زمان با حذف در جریان بود دیگر نمی تواند تنظیمات را دوباره به نود بفرستد. زدن دوباره حذف (وب یا ربات) برای نودی که حذف شده خطا نمی دهد.
- صفر شدن دوره ای مصرف، ترافیکی را که هم زمان شمرده شده بود دیگر گم نمی کند.
- **چیدمان بهتر در صفحه های بزرگ**: روی مانیتور های پهن (از 1600 پیکسل) محتوا عرض بیشتری می گیرد و حاشیه های خالی دو طرف کمتر شده است. کارت های نود ها، مدیران و گروه ها کل ردیف را پر می کنند؛ صفحه بروزرسانی پنل، حمایت و تب «پایه» پیکربندی Xray روی صفحه پهن دو ستونی شده اند؛ گیج های داشبورد وسط کارت می نشینند؛ کانفیگ های صفحه اشتراک دو تا در هر ردیف. چیدمان موبایل تغییری نکرده است.
- مهاجرت پایگاه داده: schema 18 (جدول traffic_retired)، فقط افزودنی

### English

- **Total user traffic no longer drops**: "Total user traffic" (dashboard, Telegram bot and `GET /system/stats`) is now the lifetime total: current users' usage plus the usage of deleted users and usage that was reset (manual, bulk or periodic reset). Before, deleting or resetting a user lowered it. Retired usage is kept per owning admin. Usage removed before this version cannot be recovered.
- **Node delete works on the first press**: deleting a node no longer waits for the node (it could take several seconds with no sign of progress, so it looked like it had failed and was pressed again). The node is removed at once and its agent is stopped in the background; the Delete button shows "Deleting…" until done. A sync running during the delete can no longer push the config back to the node. Pressing delete again (web or bot) for a node already deleted is not an error.
- A periodic usage reset no longer loses traffic counted at the same moment.
- **Better use of wide screens**: on wide monitors (1600 px and up) content gets more width with less empty margin on both sides. Node, admin and group cards fill the row; the Panel update page, Support page and the Xray config Basic tab use two columns on wide screens; dashboard gauges sit centred in their card; the subscription page lists two configs per row. The mobile layout is unchanged.
- Database migration: schema 18 (traffic_retired table), additive only

## v0.3.18 (2026-12-10)

### فارسی

- **شمارنده ترافیک تانل**: هر تانل ترافیکی را که می برد، به تفکیک پورت، روی سرور ورودی می شمارد (آپلود و دانلود). کارت تانل مجموع را نشان می دهد و جزئیات تانل نمودار ساعتی یا روزانه تا 31 روز و سهم هر پورت را. شمارش با nftables در کرنل است و برای همه پروتکل ها یکسان کار می کند؛ روی سرور ورودی `nft` و ایجنت جدید لازم است. [راهنما](docs/fa/tunnels.md)
- **پروتکل های تازه تانل**: frp (tcp، kcp، websocket)، Chisel (tls، ws)، Hysteria 2 (quic، salamander)، TUIC (با sing-box)، kcptun (رله GOST روی KCP) و udp2raw (faketcp، udp، icmp)، و تانل SSH داخل خود Veilon. همه TCP می برند و همه جز SSH، UDP هم؛ IP واقعی کاربر برای همه کار می کند. نسخه ابزار ها ثابت است و با sha256 بررسی می شود. نود ها برای این پروتکل ها ایجنت جدید لازم دارند (قابلیت `tunnel_more`)؛ udp2raw روی هر دو سرور root و `iptables` لازم دارد. [راهنما](docs/fa/tunnels.md)
- **Hysteria 2 بدون راه اندازی دوباره**: ساختن، ویرایش یا حذف ورودی ای که از تانل Hysteria 2 ارائه می شود (و هر تغییر پورت TCP آن) دیگر دو سر تانل را دوباره راه اندازی نمی کند؛ اولین اتصال بعد از تغییر هم کار می کند (قبلا کلاینت گاهی به پروسه قدیمی سرور خروجی وصل می ماند و اتصال های چند ثانیه اول خطا می داد). Veilon پورت های TCP را خودش از SOCKS5 کلاینت Hysteria رد می کند و روی سرور خروجی فقط مقصد های همان تانل را اجازه می دهد. [راهنما](docs/fa/tunnels.md)
- **شروع دوباره تانل**: دکمه **شروع دوباره** در ویرایش تانل هر دو سر را از نو راه اندازی می کند (API: `POST /tunnels/{id}/restart`). نود ها ایجنت جدید لازم دارند.
- **تانل ها در ربات تلگرام**: بخش **🚇 تانل ها** با وضعیت و ترافیک ↓/↑ هر تانل، جزئیات (پروتکل، سرور ها، پورت ها، ترافیک هر پورت و خلاصه ۳۰ روز اخیر) و روشن و خاموش کردن، شروع دوباره و حذف با تایید. ساختن تانل از پنل وب است. [راهنما](docs/fa/telegram-bot.md)
- ربات: پیام نتیجه بعد از صفحه «لطفا صبر کنید» (مثل حذف نود یا راه اندازی دوباره هسته) گم می شد؛ حالا بالای صفحه بعدی نمایش داده می شود.
- مهاجرت پایگاه داده: schema 17 (جدول های tunnel_totals و tunnel_traffic)، فقط افزودنی

### English

- **Tunnel traffic counter**: each tunnel counts what it carries, per port, on its entry server (upload and download). The card shows the totals and the tunnel's detail an hourly or daily chart up to 31 days and each port's share. Counted in the kernel with nftables, the same for every protocol; needs `nft` on the entry server and the new agent. API: `traffic` on each tunnel and `GET /tunnels/{id}/traffic`. [Guide](docs/en/tunnels.md)
- **New tunnel protocols**: frp (tcp, kcp, websocket), Chisel (tls, ws), Hysteria 2 (quic, salamander), TUIC (sing-box), kcptun (GOST relay over KCP) and udp2raw (faketcp, udp, icmp), plus an SSH tunnel built into Veilon. All carry TCP and all but SSH carry UDP too; the real client IP works on all of them. Tool versions are pinned and checked by sha256. Nodes need the new agent for these protocols (cap `tunnel_more`); udp2raw needs root and `iptables` on both servers. [Guide](docs/en/tunnels.md)
- **Hysteria 2 without restarts**: creating, editing or deleting an inbound served through a Hysteria 2 tunnel (or any change of its TCP ports) no longer restarts both ends, and the first connection after the change works (before, the client could stay on the exit's old process and the first seconds of connections failed). Veilon carries the TCP ports itself through the Hysteria client's SOCKS5 and lets only the tunnel's own targets through on the exit server. [Guide](docs/en/tunnels.md)
- **Tunnel restart**: a **Restart** button in the tunnel's edit sheet starts both ends again (API: `POST /tunnels/{id}/restart`). Nodes need the new agent.
- **Tunnels in the Telegram bot**: a **🚇 Tunnels** section with each tunnel's state and ↓/↑ traffic, the detail (protocol, servers, ports, per-port traffic and a last-30-days summary), and on/off, restart and delete with confirmation. Tunnels are created in the web panel. [Guide](docs/en/telegram-bot.md)
- Bot: the result message after a "please wait" screen (such as node delete or core restart) was lost; it now shows on top of the next screen.
- Database migration: schema 17 (tunnel_totals and tunnel_traffic tables), additive only

## v0.3.17 (2026-12-10)

### فارسی

- **فیلتر محتوای بزرگسالان**: بستن سایت های بزرگسالان (دسته `category-porn` فایل `geosite.dat`) با یک سوییچ کلی در **تنظیمات ← مسدودسازی** و گزینه **ارث بری / روشن / خاموش** برای هر گروه و هر کاربر؛ تنظیم کاربر بر گروه و گروه بر تنظیم کلی مقدم است. روی Xray و sing-box در سرور اصلی و نود ها کار می کند (sniffing برای ورودی های آن کاربران روشن می شود، فقط برای مسیریابی). در WireGuard و AmneziaWG فقط DNS خانواده کلادفلر در کانفیگ گذاشته می شود و قابل دور زدن است. در ربات تلگرام هم هست. [راهنما](docs/fa/adult-filter.md)
- روشن و خاموش کردن **بستن تبلیغات**، **بستن تورنت** و فیلتر بزرگسالان در تنظیمات حالا همان لحظه روی سرور اصلی و نود ها اعمال می شود (قبلا تا تغییر بعدی منتظر می ماند).
- مهاجرت پایگاه داده: schema 16 (ستون های users.adult_filter و user_groups.adult_filter)، فقط افزودنی
- **IP واقعی کاربر از طریق تانل**: ورودی های Xray که از تانل ارائه می شوند حالا IP واقعی کاربر را می بینند (PROXY protocol نسخه 2)، پس محدودیت IP، لاگ IP و مسدود کردن IP برایشان کار می کند؛ IP مسدود شده روی پورت تانل سرور ورودی بسته می شود. برای رله GOST، Xray reverse، Backhaul و Rathole؛ فوروارد ساده GOST پشتیبانی نمی شود. هر دو سر تانل باید ایجنت جدید داشته باشند. این ورودی ها روی سرور خروجی فقط روی 127.0.0.1 گوش می دهند و دیگر مستقیم در دسترس نیستند. UDP، sing-box، MTProto و AmneziaWG پوشش داده نمی شوند. آدرس سرور ها هیچ وقت شمرده یا مسدود نمی شود. [راهنما](docs/fa/tunnels.md)
- کارت **ترافیک به تفکیک سرور** دیگر ردیف «نود حذف شده» نشان نمی دهد: با حذف نود، آمار ترافیک آن سرور هم پاک می شود، ردیف های جامانده از نسخه های قبل هنگام اجرای پنل پاک می شوند و **مجموع همه سرورها** با ردیف های نمایش داده شده برابر است. مصرف شمرده شده کاربران تغییری نمی کند.
- منوی **بیشتر** در موبایل حالا داخل صفحه جا می شود: ارتفاعش به فضای بین نوار پایین و بالای صفحه (با ناحیه امن) محدود است و فهرست گزینه ها اسکرول می خورد، تا بالاترین گزینه هم در دسترس باشد؛ انتخاب زبان و پوسته پایین منو همیشه دیده می شود.

### English

- **Adult content filter**: block adult sites (the `category-porn` category of `geosite.dat`) with a panel-wide switch in **Settings → Blocking** and **Inherit / On / Off** for each group and each user; the user wins over the group, the group over the panel-wide switch. Works on Xray and sing-box on the main server and nodes (inbounds with such users get sniffing, for routing only). On WireGuard and AmneziaWG only Cloudflare's family DNS is put in the config, which can be bypassed. Also in the Telegram bot. [Guide](docs/en/adult-filter.md)
- Switching **ad blocking**, **torrent blocking** and the adult filter in Settings now applies at once on the main server and nodes (before, it waited for the next other change).
- Database migration: schema 16 (users.adult_filter and user_groups.adult_filter columns), additive only
- **Real client IP through tunnels**: Xray inbounds served through a tunnel now see the client's real IP (PROXY protocol v2), so IP limits, the IP log and IP bans work for them; a banned IP is dropped on the entry server's tunnel port. Works with GOST relay, Xray reverse, Backhaul and Rathole; GOST plain forward is not supported. Both ends of the tunnel need the new agent. On the exit server these inbounds listen on 127.0.0.1 only and are no longer reachable directly. UDP, sing-box, MTProto and AmneziaWG are not covered. Server addresses are never counted or banned. [Guide](docs/en/tunnels.md)
- The **Traffic by server** card no longer shows a "Removed node" row: deleting a node deletes its per-server traffic stats, rows left by older versions are removed when the panel starts, and **All servers** matches the rows shown. Users' counted usage is unchanged.
- The mobile **More** menu now fits the screen: its height is capped to the space between the bottom bar and the top of the screen (safe area included) and the item list scrolls, so the top item is reachable again; the language and theme switches at the bottom stay visible.

## v0.3.16 (2026-11-30)

### فارسی

- **تانل ها**: صفحه تازه **تانل ها** برای وصل کردن دو سرور (سرور اصلی یا نود) با Backhaul، Rathole، GOST یا Xray reverse؛ انتخاب پروتکل، سرور ورودی و خروجی و پورت ها، وضعیت زنده و تاخیر، قفل پورت مثل ورودی ها. در فرم ورودی گزینه **ارائه از طریق تانل** هست و لینک ها با آدرس و پورت سرور ورودی ساخته می شوند. نود ها به ایجنت نسخه جدید نیاز دارند. [راهنما](docs/fa/tunnels.md)
- مهاجرت پایگاه داده: schema 15 (جدول tunnels و ستون های inbounds.tunnel_id و tunnel_port)، فقط افزودنی

### English

- **Tunnels**: a new **Tunnels** page connects two servers (main server or nodes) with Backhaul, Rathole, GOST or Xray reverse: pick the protocol, entry and exit servers and ports, with live status and latency and ports locked like inbounds. The inbound form gets **Serve through a tunnel**, and links use the entry server's address and port. Nodes need the new agent. [Guide](docs/en/tunnels.md)
- Database migration: schema 15 (tunnels table, inbounds.tunnel_id and tunnel_port columns), additive only

## v0.3.15 (2026-11-21)

### فارسی

- **قفل بازه پرش پورت Hysteria 2 مثل پورت**: هر بازه پرش پورت روی هر سرور فقط مال یک ورودی است. فرم ورودی حالا همان لحظه تایپ (مثل پورت) جلوی بازه ای را می گیرد که با بازه پرش ورودی دیگری روی همان سرور هم پوشانی دارد یا پورت UDP ورودی دیگری را در بر می گیرد، و پورت UDP داخل بازه پرش ورودی دیگر را هم نمی پذیرد؛ پیام، نام ورودی و سرور (سرور اصلی یا نود) را می گوید. سرور همین قانون را در ساخت و ویرایش (وب، ربات و API) اعمال می کند. ورودی های روی سرورهای جدا یا روی دو IP گوش دادن متفاوت با هم تداخل ندارند.

### English

- **Hysteria 2 hop ranges locked like ports**: each port hopping range belongs to one inbound per server. The inbound form now blocks, as you type (like the port), a range that overlaps another inbound's hop range on the same server or covers another inbound's UDP port, and a UDP port inside another inbound's hop range; the message names the inbound and the server (main server or node). The server enforces the same rule on create and edit (web, bot and API). Inbounds on different servers or on two different listen IPs do not clash.

## v0.3.14 (2026-11-14)

### فارسی

- **یادداشت شخصی و توضیحات برای کاربر**: یادداشت هر کاربر حالا **یادداشت شخصی** نام دارد و فقط مدیر ها آن را می بینند: روی کارت کاربر در فهرست (فشرده و بزرگ)، بالای جزئیات کاربر با متن کامل و در ربات تلگرام. فیلد تازه **توضیحات برای کاربر** (حداکثر ۱۰۰۰ نویسه) پایین صفحه اشتراک کاربر در یک کارت نمایش داده می شود، با حفظ خط ها و جهت خودکار راست به چپ یا چپ به راست؛ نشانی های http و https، لینک های t.me و @نام کاربری تلگرام قابل کلیک هستند و متن هرگز به شکل HTML اجرا نمی شود. برای برنامه هایی مثل Happ و Hiddify همان متن در سرآیند `announce` هم فرستاده می شود. هر دو به طور پیش فرض خالی هستند. در فرم وب، ربات (ویرایش ← **توضیحات برای کاربر**) و API (`description`) هست. [API](docs/api-v1.md)
- مهاجرت پایگاه داده: schema 14 (ستون users.description)، فقط افزودنی

### English

- **Private note and description for the user**: the user's note is now the **Private note**, seen by admins only: on the user card in the list (compact and large), in full at the top of the user details, and in the Telegram bot. A new **Description for the user** field (up to 1000 characters) is shown in a card at the bottom of the user's subscription page, keeping line breaks with automatic right-to-left or left-to-right direction; http and https URLs, t.me links and Telegram @handles are clickable, and the text is never rendered as HTML. Clients such as Happ and Hiddify also get it in the `announce` header. Both are empty by default. In the web form, the bot (Edit → **Description for the user**) and the API (`description`). [API](docs/api-v1.md)
- Database migration: schema 14 (users.description column), additive only

## v0.3.13 (2026-11-14)

### فارسی

- **فایروال هر کاربر**: در فرم کاربر بخش تازه **فایروال** برای بستن دامنه ها و IP ها فقط برای همان کاربر، تا وقتی که حذفشان کنید. قالب ها: دامنه (با همه زیر دامنه ها؛ `domain:`، `*.` و نشانی کامل هم پذیرفته می شوند)، `full:` برای فقط همان نام، `regexp:`، آدرس IPv4 یا IPv6 و بازه CIDR (بزرگ ترین بازه /8 برای IPv4 و /16 برای IPv6). حداکثر ۲۰۰ مورد برای هر کاربر و هر مورد حداکثر ۲۵۳ نویسه. روی Xray (blackhole) و sing-box (reject) همه قالب ها اعمال می شوند و روی AmneziaWG فقط IP و CIDR نسخه ۴ (nftables، جدول `inet veilon_userfw`). مورد IP ترافیکی را که با نام دامنه می رسد نمی بندد، پس دامنه را هم اضافه کنید. ذخیره کردن هسته ها را کوتاه دوباره راه اندازی می کند. برچسب فایروال در فهرست کاربران، در ربات تلگرام (صفحه کاربر ← **🛡 فایروال**) و API (`firewall` در کاربر و `/users/{id}/firewall`) هم هست. برای موارد AmneziaWG روی نودها برنامه نود همین نسخه لازم است (هشدار در کارت نود و ربات). [راهنما](docs/fa/user-firewall.md)
- رفع اشکال: وقتی محدودیت سرعت آخرین کاربر AmneziaWG برداشته می شد، فهرست خالی به نودها نمی رسید و محدودیت قبلی روی نود می ماند
- مهاجرت پایگاه داده: schema 13 (ستون users.firewall)، فقط افزودنی

### English

- **Per-user firewall**: a new **Firewall** section in the user form blocks domains and IPs for that user only, until you remove them. Formats: a domain (with every subdomain; `domain:`, `*.` and a full URL are accepted too), `full:` for exactly that name, `regexp:`, an IPv4 or IPv6 address and a CIDR range (widest /8 for IPv4 and /16 for IPv6). At most 200 entries per user, each at most 253 characters. Xray (blackhole) and sing-box (reject) apply every format; AmneziaWG applies IPv4 addresses and ranges only (nftables, table `inet veilon_userfw`). An IP entry does not block traffic that reaches the site by its domain name, so add the domain too. Saving restarts the cores briefly. A firewall badge in the user list, and also in the Telegram bot (user screen → **🛡 Firewall**) and the API (`firewall` on the user and `/users/{id}/firewall`). Nodes need this release's node agent for AmneziaWG entries (the node card and the bot warn). [Guide](docs/en/user-firewall.md)
- Fix: when the speed limit of the last limited AmneziaWG user was removed, the empty list never reached nodes and the old limit stayed on the node
- Database migration: schema 13 (users.firewall column), additive only

## v0.3.12 (2026-11-13)

### فارسی

- ساختن ورودی از ربات تلگرام با همه انتخاب های فرم وب برای هر پروتکل: نوع انتقال (RAW، WS، gRPC، HTTPUpgrade، XHTTP، mKCP) و امنیت (بدون امنیت، TLS، Reality؛ فقط ترکیب های مجاز آن پروتکل و انتقال) با دکمه، و گواهی یا گواهی خودامضا، SNI، ALPN، اثر انگشت، تنظیمات Reality، رمزگذاری VLESS، Flow، روش Shadowsocks، تنظیمات Hysteria 2 و پرش پورت، TUIC، MASQUE، ShadowTLS، AnyTLS، NaiveProxy، WireGuard و AmneziaWG، شنود و محل اجرا. یک سوال در هر صفحه با دکمه بازگشت و صفحه بررسی نهایی؛ مقدار معمول فقط به شکل دکمه پیشنهاد می شود. در صفحه هر ورودی دکمه تازه **🔧 امنیت و انتقال** برای تغییر امنیت و انتقال. جدول ترکیب های مجاز بین سرور، فرم وب و ربات مشترک است و آزمون ها یکسان بودن آن را در Go و TypeScript بررسی می کنند. [راهنما](docs/fa/telegram-bot.md)
- سه پروتکل تازه با sing-box روی سرور اصلی: **ShadowTLS** (نسخه ۳، دست دهی یک سایت واقعی با TLS 1.3 و Shadowsocks 2022 درون آن، با رمز و کلید جدا برای هر کاربر)، **AnyTLS** (با طرح padding دلخواه) و **NaiveProxy** (پراکسی HTTPS با پشته شبکه کروم؛ فقط با گواهی یک CA واقعی، چون کلاینت هایش گواهی خودامضا را نمی پذیرند). مصرف هر کاربر از راه پل Xray دقیق شمرده می شود و محدودیت IP، IP های مسدود و قوانین مسیریابی روی آنها هم کار می کنند. لینک `anytls://` و `naive+https://`؛ ShadowTLS لینک استاندارد ندارد و از اشتراک sing-box یا Clash گرفته می شود؛ NaiveProxy در Clash و JSON Xray نمی آید. در ربات تلگرام و API هم هست. [راهنما](docs/fa/singbox-protocols.md)
- **پرش پورت Hysteria 2** روی سرور اصلی و نودها: در فرم ورودی Hysteria 2 تا ۴ بازه UDP و فاصله پرش. سرور با جدول nftables به نام `inet veilon_hop` بازه ها را به پورت ورودی می فرستد؛ بازه را در فایروال سرویس دهنده ابری هم باز کنید. لینک ها (`mport`)، sing-box، Clash و JSON Xray (ماسک `udphop`) آن را دارند. تداخل بازه با پورت UDP یا بازه ورودی دیگر روی همان سرور پذیرفته نمی شود. روی نودها برنامه نود همین نسخه لازم است؛ نود قدیمی تر بدون پرش پورت کار می کند. در ربات تلگرام (**🔀 پرش پورت**) و API (`hop_ports` و `hop_interval`) هم هست. [راهنما](docs/fa/singbox-protocols.md)
- تغییر نسخه Xray-core نودها از پنل: روی نسخه Xray در کارت نود یا فرم ویرایش آن بزنید تا مثل کارت Xray داشبورد، پنج نسخه پایدار آخر رسمی و نسخه فعلی را ببینید. نود فایل رسمی را دانلود و با checksum انتشار بررسی می کند، تنظیمات فعلی را با آن آزمایش می کند، از نسخه فعلی پشتیبان می گیرد و Xray را دوباره راه اندازی می کند؛ اگر بالا نیاید نسخه قبلی خودکار برمی گردد. مراحل و نتیجه در کارت نشان داده می شوند و ورودی هایی که به خاطر Xray قدیمی کنار گذاشته شده بودند بعد از نصب برمی گردند. در ربات تلگرام دکمه **🧩 نسخه Xray** در صفحه نود و در API `POST /nodes/{id}/xray` هم هست. به برنامه نود همین نسخه نیاز دارد (برای نود قدیمی تر نوشته می شود اول نود را بروزرسانی کنید). [راهنما](docs/fa/nodes.md)

### English

- Inbound creation in the Telegram bot with every choice of the web form for every protocol: transport (RAW, WS, gRPC, HTTPUpgrade, XHTTP, mKCP) and security (none, TLS, Reality; only the combinations the protocol and transport allow) from buttons, plus certificate or a new self-signed one, SNI, ALPN, fingerprint, Reality settings, VLESS Encryption, Flow, Shadowsocks cipher, Hysteria 2 settings and port hopping, TUIC, MASQUE, ShadowTLS, AnyTLS, NaiveProxy, WireGuard and AmneziaWG settings, sniffing and placement. One question per screen with a back button and a final review; usual values are only offered as buttons. A new **🔧 Security and transport** button on each inbound's screen changes them later. The table of allowed combinations is shared by the server, the web form and the bot, and tests check that the Go and TypeScript copies agree. [Guide](docs/en/telegram-bot.md)
- Three new protocols on sing-box on the main server: **ShadowTLS** (v3, a real TLS 1.3 site's handshake with Shadowsocks 2022 inside, with a password and key per user), **AnyTLS** (with an optional padding scheme) and **NaiveProxy** (HTTPS proxy with Chrome's network stack; only with a certificate from a real CA, since its clients reject self-signed ones). Traffic is counted exactly per user through the Xray bridge, and IP limits, blocked IPs and routing rules apply. `anytls://` and `naive+https://` links; ShadowTLS has no standard link and comes in the sing-box and Clash subscriptions; NaiveProxy is left out of Clash and Xray JSON. Also in the Telegram bot and the API. [Guide](docs/en/singbox-protocols.md)
- **Hysteria 2 port hopping** on the main server and nodes: up to 4 UDP ranges and a hop interval in the Hysteria 2 inbound form. The server redirects the ranges to the inbound port with an nftables table `inet veilon_hop`; open the range in your cloud provider's firewall too. Links (`mport`), sing-box, Clash and Xray JSON (`udphop` mask) carry it. A range that clashes with another inbound's UDP port or range on the same server is refused. Nodes need this release's node agent; older nodes keep working without hopping. Also in the Telegram bot (**🔀 Port hopping**) and the API (`hop_ports`, `hop_interval`). [Guide](docs/en/singbox-protocols.md)
- Change a node's Xray-core version from the panel: tap the Xray version on the node card or in its edit form to see, like the dashboard's Xray card, the five newest stable official releases plus the current one. The node downloads the official release and checks it against the release checksum, tests its current config with it, keeps a backup and restarts Xray; if it does not stay up, the previous version is restored automatically. The steps and the outcome show on the card, and inbounds that were left out for an old Xray come back after the install. Also in the Telegram bot (**🧩 Xray version** on the node screen) and the API (`POST /nodes/{id}/xray`). Needs this release's node agent (older nodes are told to update the node first). [Guide](docs/en/nodes.md)

## v0.3.11 (2026-11-13)

### فارسی

- ورودی تازه **SOCKS** (پراکسی SOCKS5 تنها، موتور Xray): ورود با نام کاربری و رمز یا بدون احراز هویت و کلید UDP. روی سرور اصلی و نودها اجرا می شود و لینک `socks://`، Clash (`socks5`)، sing-box و اشتراک JSON دارد. بدون احراز هویت مصرف کاربران جدا شمرده نمی شود و محدودیت های کاربران روی آن کار نمی کند (هشدار در فرم ورودی). [راهنما](docs/fa/socks-proxy-login.md)
- ورود پراکسی دلخواه برای هر کاربر: نام کاربری و رمز اختیاری برای ورودی های HTTP، Mixed و SOCKS در فرم کاربر (فقط وقتی یکی از این ورودی ها انتخاب شده باشد نشان داده می شود)، در API (`proxy_username` و `proxy_password`) و ربات تلگرام. خالی یعنی همان ورود خودکار قبلی. نام کاربری بین کاربران یکتا است و مصرف، آنلاین بودن و محدودیت های IP و سرعت همچنان به همان کاربر نسبت داده می شوند. روی نودها برنامه نود همین نسخه لازم است
- **رمزگذاری VLESS** (VLESS Encryption، Xray نسخه ۲۵.۹.۵ به بعد) در فرم ورودی VLESS: کلید سرور X25519 یا ML-KEM-768 (پساکوانتومی)، ظاهر native، xorpub یا random، اتصال دوباره 0-RTT (با عمر بلیت) یا 1-RTT، ساخت کلید در پنل با Xray نصب شده، و Vision روی همه انتقال ها وقتی رمزگذاری روشن است. لینک ها، Clash و JSON رشته encryption را دارند؛ sing-box این قابلیت را ندارد و این ورودی ها در خروجی sing-box نمی آیند. روی نودها هم کار می کند، در ربات تلگرام و API (`vless_encryption`، `POST /inbounds/vless-enc-keys`) هم هست. بدون تغییر پایگاه داده. [راهنما](docs/fa/vless-encryption.md)
- **تنظیمات پیشرفته ورودی** (امنیت و انتقال Xray) در بخش بسته **تنظیمات پیشرفته** مرحله های اتصال و امنیت فرم ورودی؛ دست نخورده همان تنظیمات قبلی می ماند: فال بک ها (VLESS و Trojan روی RAW با TLS یا Reality)، TLS (کمترین و بیشترین نسخه، cipher ها، رد SNI ناشناس، پین گواهی در تنظیمات کلاینت، ECH با ساخت کلید)، Reality (ML-DSA-65 با ساخت کلید، نسخه کلاینت، اختلاف ساعت، محدودیت سرعت فال بک)، سوکت و PROXY protocol، پوشش هدر HTTP روی RAW، هدر ها و heartbeat در WS و HTTPUpgrade، تنظیمات gRPC، XHTTP (padding، اندازه POST، xmux، دانلود از آدرس دیگر مثل CDN)، انتقال تازه mKCP، UDP و انتقال های تازه برای Shadowsocks، Hysteria 2 (کنترل ازدحام و masquerade)، TUIC، ماسک های fragment و noise سمت سرور، پروکسی معکوس VLESS (پل) با دانلود تنظیمات پل و جزئیات شنود. لینک ها، Clash، sing-box و JSON هر چه کلاینت پشتیبانی می کند را دارند. روی نودها هم کار می کند، در ربات تلگرام (**⚙️ تنظیمات پیشرفته**) و API (`advanced`، `POST /inbounds/mldsa65-keys`، `POST /inbounds/ech-keys`، `GET /inbounds/{id}/reverse-bridge`) هم هست. بدون تغییر پایگاه داده. [راهنما](docs/fa/xray-advanced.md)
- بررسی نسخه Xray-core برای تنظیمات پیشرفته و رمزگذاری VLESS: اگر Xray-core سرور اصلی یا یک نود برای تنظیمی که اضافه می کنید قدیمی باشد ذخیره نمی شود، و اگر بعدا معلوم شود قدیمی است فقط همان ورودی روی همان سرور کنار گذاشته می شود و بقیه ورودی ها کار می کنند. هشدار در فرم ورودی، کارت ورودی و کارت نود، و در ربات تلگرام (صفحه ورودی و نود)؛ در API `xray_needs` و `xray_too_old`. [راهنما](docs/fa/xray-advanced.md)
- مهاجرت پایگاه داده: schema 12 (ستون های users.proxy_username و users.proxy_password و ایندکس یکتای نام های غیر خالی)، فقط افزودنی

### English

- New **SOCKS** inbound (plain SOCKS5 proxy on Xray): sign in with username and password or no authentication, plus a UDP switch. Runs on the main server and on nodes, with `socks://` links, Clash (`socks5`), sing-box and JSON subscription entries. Without authentication users cannot be counted individually and their limits do not apply (the inbound form warns about it). [Guide](docs/en/socks-proxy-login.md)
- Custom proxy login per user: an optional username and password for HTTP, Mixed and SOCKS inbounds in the user form (shown only while one of these inbounds is selected), in the API (`proxy_username`, `proxy_password`) and in the Telegram bot. Empty keeps the previous automatic login. The username is unique across users, and traffic, online state and IP and speed limits still belong to the same user. Nodes need this release's node agent
- **VLESS Encryption** (Xray 25.9.5+) in the VLESS inbound form: X25519 or ML-KEM-768 (post-quantum) server key, native, xorpub or random appearance, 0-RTT (with a ticket lifetime) or 1-RTT reconnects, in-panel key generation with the installed Xray, and Vision on every transport while encryption is on. Links, Clash and JSON carry the encryption string; sing-box has no support, so these inbounds are left out of its output. Works on nodes, in the Telegram bot and the API (`vless_encryption`, `POST /inbounds/vless-enc-keys`). No database change. [Guide](docs/en/vless-encryption.md)
- **Advanced inbound settings** (Xray security and transport) in a collapsed **Advanced settings** block on the connection and security steps of the inbound form; untouched, the config stays as before: fallbacks (VLESS and Trojan on RAW with TLS or Reality), TLS (min and max version, ciphers, reject unknown SNI, certificate pin in client configs, ECH with key generation), Reality (ML-DSA-65 with key generation, client versions, clock difference, fallback rate limits), socket and PROXY protocol, HTTP header obfuscation on RAW, WS and HTTPUpgrade headers and heartbeat, gRPC options, XHTTP (padding, POST sizes, xmux, download through another address such as a CDN), the new mKCP transport, UDP switch and new transports for Shadowsocks, Hysteria 2 congestion and masquerade, TUIC options, server-side fragment and noise masks, VLESS reverse proxy (bridge) with a bridge config download, and sniffing details. Links, Clash, sing-box and JSON carry what each client supports. Works on nodes, in the Telegram bot (**⚙️ Advanced settings**) and the API (`advanced`, `POST /inbounds/mldsa65-keys`, `POST /inbounds/ech-keys`, `GET /inbounds/{id}/reverse-bridge`). No database change. [Guide](docs/en/xray-advanced.md)
- Xray-core version check for advanced settings and VLESS Encryption: saving is refused when the main server or a node is known to run an Xray-core too old for a setting being added, and a server found too old later leaves out only that inbound while its other inbounds keep running. Warnings in the inbound form, the inbound card and the node card, and in the Telegram bot (inbound and node screens); `xray_needs` and `xray_too_old` in the API. [Guide](docs/en/xray-advanced.md)
- Database migration: schema 12 (users.proxy_username and users.proxy_password columns and a unique index on non-empty names), additive only

## v0.3.10 (2026-11-13)

### فارسی

- ربات تلگرام انگلیسی هم صحبت می کند: اولین `/start` می پرسد زبان فارسی باشد یا انگلیسی، انتخاب هر مدیر جدا ذخیره می شود و از دکمه **🌐 زبان** در منوی اصلی (یا `/lang`) عوض می شود. در انگلیسی تاریخ ها میلادی و عدد ها لاتین هستند و اعلان ها هم به زبان هر مدیر فرستاده می شوند

### English

- The Telegram bot now speaks English too: the first `/start` asks for Persian or English, each admin's choice is saved separately and can be changed with the **🌐 Language** button in the main menu (or `/lang`). In English, dates are Gregorian and digits are Latin, and notifications go out in each admin's language

## v0.3.9 (2026-11-12)

### فارسی

- محدودیت سرعت برای کاربران AmneziaWG: همان محدودیت دانلود و آپلود فرم کاربر اکنون روی ورودی های AmneziaWG هم اعمال می شود. هر کاربر AmneziaWG آدرس داخلی تونل خودش را دارد، پس محدودیت فقط بر اساس همان آدرس اعمال می شود: دانلود با tc روی رابط همان ورودی (`vawg<شماره ورودی>`) و آپلود با یک محدودکننده nftables برای هر کاربر (`table inet veilon_awgshape`) که بین همه ورودی های AmneziaWG آن کاربر مشترک است. کاربر بدون محدودیت روی همان ورودی با سرعت کامل کار می کند. محدودیت سرعت Xray و TUIC مثل قبل کار می کند و جداست. برای سرور اصلی و نودها (برنامه نود این نسخه؛ نودهای قدیمی تر کاربران AmneziaWG را محدود نمی کنند). MTProto همچنان محدودیت سرعت ندارد
- ربات تلگرام برای مدیریت پنل: کاربران، ورودی ها، نودها، وضعیت سرور، بروزرسانی پنل، پشتیبان و بازگردانی، تنظیمات Xray، تنظیمات پنل، مدیران و گزارش فعالیت، با تایید برای کارهای خطرناک. ربات داخل خود پنل اجرا می شود و فقط به شناسه های عددی مدیران جواب می دهد. [راهنما](docs/fa/telegram-bot.md)
- اعلان ها در تلگرام: ۹۰ و ۱۰۰ درصد حجم کاربر، کمتر از یک روز تا انقضا و منقضی شدن، قطع و وصل شدن نود، نسخه تازه پنل. هر نوع جدا روشن یا خاموش می شود و هر رویداد یک بار اعلام می شود
- صفحه تازه **بیشتر ← ربات تلگرام** (فقط مدیر ارشد): توکن (فقط بخشی از آن نشان داده می شود و خالی گذاشتن آن توکن فعلی را نگه می دارد)، شناسه مدیران (عدد فارسی هم پذیرفته می شود)، پروکسی اختیاری، روشن و خاموش، اعلان ها، دکمه پیام آزمایشی با نتیجه برای هر مدیر و وضعیت زنده ربات
- پشتیبان پایگاه داده از ربات (SQLite و PostgreSQL) و بازگردانی با بررسی فایل، نسخه ایمنی از پایگاه داده فعلی و راه اندازی دوباره خودکار پنل؛ سقف دریافت فایل در ربات تلگرام ۲۰ مگابایت است
- مدیران را می توان غیرفعال کرد (کلید در صفحه مدیران وب و در ربات): مدیر غیرفعال نمی تواند وارد شود و توکن های او پذیرفته نمی شوند؛ آخرین مدیر ارشد فعال را نمی توان غیرفعال کرد
- گزارش فعالیت را می توان بر اساس مدیر فیلتر کرد (API: `GET /audit?admin=`)؛ کارهای ربات با نام `telegram:<شناسه>` ثبت می شوند
- مهاجرت پایگاه داده: schema 10 (جدول telegram_notices برای جلوگیری از اعلان تکراری) و schema 11 (ستون admins.disabled)، هر دو فقط افزودنی

### English

- Speed limits for AmneziaWG users: the user form's download and upload limits now apply on AmneziaWG inbounds too. Every AmneziaWG user has its own tunnel address, so the limit is applied by that address only: download by tc on the inbound's interface (`vawg<inbound id>`), upload by one nftables limiter per user (`table inet veilon_awgshape`) shared across all of that user's AmneziaWG inbounds. A user with no limit on the same inbound runs at full speed. Xray and TUIC speed limits work as before and separately. Main server and nodes (this release's node agent; older agents do not limit AmneziaWG users). MTProto still has no speed limits
- Telegram bot to manage the panel: users, inbounds, nodes, server status, panel update, backup and restore, Xray settings, panel settings, admins and the event log, with confirmation for risky actions. The bot runs inside the panel and answers only the admins' numeric ids. [Guide](docs/en/telegram-bot.md)
- Telegram notifications: a user at 90% and 100% of their data, less than a day before expiry and expired, a node going offline and coming back, a new panel release. Each type can be switched on or off, and each event is announced once
- New page **More → Telegram bot** (full admins only): token (only a hint is shown; leaving it empty keeps the current one), admin ids (Persian digits work), optional proxy, on/off, notifications, a test message button with a result per admin, and the bot's live status
- Database backup from the bot (SQLite and PostgreSQL) and restore with a file check, a safety copy of the current database and an automatic panel restart; Telegram bots can receive files up to 20 MB
- Admins can be disabled (a switch on the web Admins page and in the bot): a disabled admin cannot sign in and their tokens are refused; the last enabled full admin cannot be disabled
- The event log can be filtered by admin (API: `GET /audit?admin=`); the bot's actions are logged as `telegram:<id>`
- Database migrations: schema 10 (telegram_notices table, so a notification is not sent twice) and schema 11 (admins.disabled column), both additive only

## v0.3.8 (2026-11-12)

### فارسی

- رفع ایراد مهم محدودیت سرعت: محدودیت سرعت یک کاربر به کاربران دیگر روی همان اینباند هم می رسید. علت: محدودیت بر اساس IP دستگاه اعمال می شد، پس هر کاربر دیگری که از همان IP وصل می شد (دو پروفایل روی یک گوشی، یک مودم یا NAT اپراتور) هم کند می شد؛ حتی ترافیک دیگر آن IP مثل AmneziaWG. اکنون هر اتصال (IP و پورت دستگاه از لاگ دسترسی) به کاربر خودش نسبت داده می شود: اتصال های کاربر محدود با nftables نشانه گذاری می شوند (`table inet veilon_shape`)، دانلود با tc روی همان نشانه و آپلود با یک قانون nftables برای هر کاربر محدود می شود. کاربر بدون محدودیت حتی روی همان اینباند و از همان IP با سرعت کامل کار می کند. برای سرور اصلی و نودها (برنامه نود این نسخه؛ نودهای قدیمی تر تا به روزرسانی مثل قبل بر اساس IP محدود می کنند). Xray و TUIC (sing-box)
- روی سرور، محدودیت سرعت اکنون به nftables هم نیاز دارد (نصب کننده آن را نصب می کند؛ بدون آن یک هشدار در لاگ ثبت می شود و محدودیت سرعت اعمال نمی شود)
- انقضای کاربر: کادر تعداد روز در «چند روز از امروز» و «شروع با اولین اتصال» در فرم کاربر جدید و ویرایش کاربر اکنون آزادانه قابل تایپ است، هر عدد صحیح از ۱ (مثلا ۱ روز)، با صفحه کلید فارسی یا انگلیسی و صفحه کلید عددی در گوشی؛ راهنمای «تعداد روز» و واحد «روز» دارد و خط «منقضی می شود در ...» همان لحظه به روز می شود. قبلا کادر عدد فارسی را نمی پذیرفت و پس از پاک کردن «۰» نشان می داد
- ورودی های AmneziaWG و MTProto (پروکسی تلگرام) حالا مثل ورودی های Xray روی نودها اجرا می شوند: در فرم ورودی «محل اجرا» را روی نودها بگذارید (گزینه «روی سرور اصلی هم اجرا شود» هم مثل قبل). نود همان موتورهای سرور اصلی را اجرا می کند (سرور داخلی AmneziaWG و mtg-multi که بار اول روی نود دانلود می شود)
- لینک ها، QR و فایل `.conf` کاربران برای این ورودی ها آدرس نود را دارند؛ ترافیک هر کاربر روی نود مثل Xray در مصرف کاربر و ترافیک نود حساب می شود؛ وضعیت آنلاین این دو با قاعده ترافیک است (فهرست اتصال باز ندارند)
- محدودیت IP روی نود برای این دو هم کار می کند: IP کاربر (endpoint های AmneziaWG که ترافیک دارند و IP های زنده MTProto) در «اتصال ها» دیده می شود و در محدودیت IP همه سرورها حساب می شود، و IP اضافه با همان قانون nftables روی پورت های نود مسدود می شود
- این قابلیت برنامه نود همین نسخه را می خواهد. نودهای v0.3.7 و قدیمی تر در فرم ورودی با «نیاز به بروزرسانی» نشان داده می شوند و برای این دو پروتکل انتخاب نمی شوند (API: خطای ۴۰۹ `node_agent_old`)؛ ورودی ای که از قبل روی چنین نودی باشد تا بروزرسانی نود روی آن اجرا نمی شود و فرم نود همین را می گوید. ورودی های Xray روی نودهای قدیمی مثل قبل کار می کنند
- بررسی پورت تکراری برای هر سرور شامل این ورودی ها هم هست
- ورودی ها و کاربران موجود سرور اصلی تغییری نمی کنند و پایگاه داده مهاجرت تازه ای ندارد (schema همان 9)

### English

- Critical speed limit fix: one user's speed limit also slowed other users on the same inbound. Cause: limits were applied by device IP, so every other user connecting from the same IP (two profiles on one phone, one router, carrier NAT) was slowed too, even other traffic of that IP such as AmneziaWG. Now each connection (client IP and port from the access log) belongs to its own user: a limited user's connections are marked with nftables (`table inet veilon_shape`), download is shaped by tc on that mark and upload is policed by one nftables rule per user. A user with no limit runs at full speed even on the same inbound and from the same IP. Main server and nodes (this release's node agent; older agents keep shaping by IP until updated). Xray and TUIC (sing-box)
- Speed limits now need nftables on the server as well (the installer installs it; without it the log shows one warning and speed limits are not applied)
- User expiry: the number of days in "Days from today" and "Start on first connect" in the new user and edit user forms can now be typed freely, any whole number from 1 (e.g. 1 day), with Persian or Latin digits and the numeric keypad on phones; it has a "Number of days" placeholder and a "days" unit, and the "Expires on ..." line updates as you type. Before, the box rejected Persian digits and showed "0" once cleared
- AmneziaWG and MTProto (Telegram proxy) inbounds can now run on nodes like Xray inbounds: set "Runs on" to nodes in the inbound form ("Also run on the main server" works as before). The node runs the same engines as the main server (the built-in AmneziaWG server and mtg-multi, downloaded on the node on first use)
- Users' links, QR codes and `.conf` files for these inbounds point at the node; each user's traffic on the node counts towards their usage and the node's traffic like Xray's; their online status uses the traffic rule (these engines have no open-connection list)
- IP limits work on nodes for these two as well: the user's IPs (AmneziaWG endpoints that send traffic, MTProto's live client addresses) show in "Connections" and count in the IP limit across all servers, and an extra IP is dropped on the node's ports with the same nftables rule
- This needs this release's node agent. Nodes on v0.3.7 or older are marked "needs update" in the inbound form and cannot be picked for these two protocols (API: `409 node_agent_old`); an inbound already placed on such a node is skipped there until the node is updated, and the node's form says so. Xray inbounds on older nodes keep working as before
- The per-server port check covers these inbounds too
- Existing inbounds and users on the main server are unchanged, and there is no new database migration (schema stays 9)

## v0.3.7 (2026-11-11)

### فارسی

- بخش «اتصال ها» در جزئیات کاربر سریع تر به روز می شود: IP تازه حدود ۲ ثانیه پس از دیده شدن در سرور اصلی ثبت می شود (قبلا تا یک دقیقه) و IP های نودها همراه پرسش ۵ ثانیه ای وضعیت آنلاین می رسند (برنامه نود این نسخه؛ نودهای قدیمی تر مثل قبل هر ۱۰ ثانیه). آخرین دیده شدن و تعداد اتصال IP های قبلی مثل قبل هر دقیقه نوشته می شود. این بخش وقتی باز است هر ۵ ثانیه تازه می شود (قبلا ۱۵ ثانیه) تا دستگاه های تازه (HWID) هم زود دیده شوند

### English

- The user's "Connections" section updates faster: a new IP is written about 2 seconds after the main server sees it (was up to a minute), and node IPs arrive with the 5-second online poll (this release's node agent; older agents keep the 10-second stats round). Last seen and hits of known IPs are still written once a minute. The section refreshes every 5 seconds while open (was 15), so new HWID devices show up quickly too

## v0.3.6 (2026-11-11)

### فارسی

- وضعیت آنلاین سریع: کاربر چند ثانیه پس از اتصال «آنلاین» می شود و حدود ۵ تا ۱۰ ثانیه پس از قطع اتصال به «آخرین اتصال» با تاریخ و ساعت درست برمی گردد؛ در کارت کاربران، جزئیات کاربر، فیلتر «آنلاین»، شمار آنلاین داشبورد و صفحه اشتراک. سرور اصلی و نودها هر ۵ ثانیه فهرست اتصال های باز Xray را می خوانند (`statsUserOnline`)، به جای قاعده قبلی «ترافیک ارسالی در ۶۰ ثانیه گذشته» که کاربری را که فقط دانلود می کرد گاهی آفلاین نشان می داد و پس از قطع تا یک دقیقه آنلاین نگه می داشت
- «آخرین اتصال» لحظه ای است که کاربر آخرین بار آنلاین دیده شد. پایگاه داده فقط هنگام وصل و قطع شدن و در طول اتصال حداکثر هر ۶۰ ثانیه یک بار نوشته می شود، نه در هر بار خواندن آمار
- نودها: برنامه نود این نسخه فهرست کاربران آنلاین را به سرور اصلی می دهد (`GET /v1/online`، قابلیت `online`). نودهای با برنامه v0.3.5 و قدیمی تر، AmneziaWG، MTProto و Xray قدیمی تر از 26.3 همان قاعده ترافیک ۶۰ ثانیه را دارند؛ کاربرانی که از مسیر داخلی وصل می شوند (TUIC از راه sing-box) هم با ترافیک سنجیده می شوند
- پنل مدیریت وقتی صفحه دیده می شود هر ۵ ثانیه وضعیت را تازه می کند و صفحه اشتراک باز هم هر ۵ ثانیه بدون بارگذاری دوباره به روز می شود (`?format=live`: داده سبک بدون ساختن کانفیگ ها)
- پس از به روزرسانی، کانفیگ Xray سرور اصلی و نودها یک بار دوباره اعمال می شود و اتصال های باز یک بار قطع و دوباره وصل می شوند

### English

- Fast online status: a user shows "Online" a few seconds after connecting and switches to "Last online" with the right date and time about 5 to 10 seconds after disconnecting, in the users cards, user details, the "Online" filter, the dashboard's online count and the subscription page. The main server and the nodes read Xray's list of open connections every 5 seconds (`statsUserOnline`) instead of the earlier rule "sent traffic in the last 60 seconds", which could show a user who was only downloading as offline and kept a user online for up to a minute after they left
- "Last online" is the moment the user was last seen online. The database is written only when a user comes online or goes offline, and at most once every 60 seconds while they stay connected, not on every stats poll
- Nodes: this release's node agent gives the main server its online users (`GET /v1/online`, capability `online`). Nodes with a v0.3.5 or older agent, AmneziaWG, MTProto and Xray older than 26.3 keep the 60-second traffic rule; users reaching Xray through the internal hop (TUIC via sing-box) are judged by traffic too
- The admin panel refreshes the status every 5 seconds while the page is visible, and an open subscription page updates itself every 5 seconds without a reload (`?format=live`: a light answer that does not render the configs)
- After the update, the Xray config of the main server and the nodes is applied once more, so open connections drop and reconnect once

## v0.3.5 (2026-11-11)

### فارسی

- بروزرسانی نود با یک دکمه: کارت هر نود نسخه برنامه نود را نشان می دهد و اگر از نسخه سرور اصلی قدیمی تر باشد، دکمه «بروزرسانی نود» دارد؛ «بروزرسانی همه نودهای قدیمی» هم همه را با هم بروزرسانی می کند (فقط مدیران کل). نود فایل مخصوص پردازنده اش را از همان منبع بروزرسانی پنل دانلود می کند، با checksum انتشار بررسی می کند، از نسخه فعلی پشتیبان می گیرد، جایگزین می کند و دوباره راه اندازی می شود؛ اگر نسخه جدید تا ۹۰ ثانیه دوباره وصل نشود، نسخه قبلی خودکار برمی گردد. گواهی نود دست نمی خورد. مراحل (دانلود، بررسی، راه اندازی، انجام شد یا خطا با دلیل) با زمان به وقت پنل نمایش داده می شوند و در گزارش فعالیت ها ثبت می شوند. API: `POST /nodes/{id}/update` و `POST /nodes/update-outdated`
- نودهایی که برنامه نود قدیمی تر از این نسخه دارند یک بار باید با «دستور نصب تازه» بروزرسانی شوند؛ کارت آن ها همین را می گوید
- حذف نود (یا برداشتن ورودی از آخرین نودش) دیگر ورودی هایی را که فقط روی نود بودند بدون بررسی پورت به سرور اصلی برنمی گرداند: اگر پورت روی سرور اصلی گرفته شده باشد، با خطای ۴۰۹ و نام ورودی و پورت رد می شود
- صفحه اشتراک: کاشی «آخرین اتصال» وقتی کاربر همین الان وصل است «آنلاین» را با نقطه سبز نشان می دهد (همان قاعده آنلاین پنل مدیریت، با احتساب اتصال از نودها)؛ در غیر این صورت مثل قبل تاریخ و ساعت آخرین اتصال. داده صفحه و `?format=status` فیلد `online` دارند

### English

- One-button node update: each node card shows its agent version and, when it is older than the main server's, an "Update node" button; "Update all outdated nodes" updates them all (sudo admins only). The node downloads the release file for its CPU from the panel's update source, checks it against the release checksums, keeps a backup, swaps the binary and restarts; if the new version does not reconnect within 90 seconds, the previous version is restored automatically. The node's certificate is untouched. Progress (downloading, verifying, restarting, done or failed with the reason) shows with times in the panel's time zone and is audit-logged. API: `POST /nodes/{id}/update` and `POST /nodes/update-outdated`
- Nodes running an agent older than this release need one last manual update with "New install command"; their card says so
- Deleting a node (or taking an inbound off its last node) no longer moves node-only inbounds back to the main server without a port check: a port already used on the main server is refused with a 409 naming the inbound and the port
- Subscription page: the "Last online" tile shows "Online" with a green dot while the user is connected (the admin panel's online rule, node traffic included); otherwise the last date and time as before. The page data and `?format=status` carry an `online` field

## v0.3.4 (2026-11-11)

### فارسی

- صفحه اشتراک برای مرورگر: وقتی کاربر لینک اشتراک را در مرورگر باز می کند، صفحه ای با طراحی پنل می بیند: وضعیت، حلقه مصرف (حجم مصرف شده از کل یا ∞)، آپلود، دانلود، روز باقی مانده، تاریخ انقضا (تقویم شمسی، به وقت پنل)، آخرین اتصال، لینک اشتراک با کپی و QR، همه کانفیگ ها با کپی و QR و «کپی همه»، و فاصله به روزرسانی خودکار. تم تیره و روشن، فارسی و انگلیسی
- برنامه های VPN (v2rayNG، Hiddify، Streisand، Shadowrocket، sing-box، کلش و ...) همان اشتراک قبلی را بدون هیچ تغییری می گیرند؛ با `?format=raw` در مرورگر هم خود اشتراک برگردانده می شود و `?format=status` داده صفحه را به صورت JSON می دهد
- کاربران غیرفعال، منقضی یا با حجم تمام شده هم صفحه را با وضعیت خودشان می بینند
- بروزرسانی پنل از تنظیمات به صفحه جداگانه «بروزرسانی پنل» در منوی «بیشتر» منتقل شد (فقط مدیران کل)؛ بنر به روزرسانی در همین صفحه نمایش داده نمی شود
- بسته شدن منوی «بیشتر» در موبایل درست شد: منو دیگر لحظه ای جابجا و جدا از نوار پایین دیده نمی شود و بسته شدن دقیقا برعکس باز شدن است. منوی حساب کاربری هم همین طور

### English

- Subscription page for browsers: opening a subscription link in a browser shows a page in the panel's design: status, a usage ring (used of total, or ∞), upload, download, days left, expiry date (Persian calendar in Persian, panel time zone), last online, the subscription link with copy and QR, every config with copy and QR plus "copy all", and the auto-update interval. Dark and light themes, Persian and English
- VPN clients (v2rayNG, Hiddify, Streisand, Shadowrocket, sing-box, clash and others) keep receiving the exact same subscription; `?format=raw` returns the subscription in a browser too, and `?format=status` returns the page data as JSON
- Disabled, expired and out-of-data users also see the page, with their status
- Panel update moved from Settings to its own "Panel update" page in the More menu (sudo admins only); the update banner is hidden on that page
- Fixed the More menu closing on mobile: it no longer flashes shifted and detached from the bottom bar, and closing is the exact reverse of opening. Same fix for the account menu

## v0.3.3 (2026-11-11)

### فارسی

- بررسی دستی به روزرسانی در تنظیمات؛ بررسی خودکار هر ۶ ساعت مثل قبل ادامه دارد
- بنر به روزرسانی جمع و جور و یک خطی شد و در صفحه تنظیمات نمایش داده نمی شود
- پیام موفقیت به روزرسانی بعد از ۱۰ ثانیه خودش بسته می شود و برای همان نسخه دوباره نمایش داده نمی شود
- پورت ورودی فقط روی همان سرور باید یکتا باشد: یک پورت (مثلا ۴۴۳) می تواند هم روی سرور اصلی و هم روی ورودی ای که فقط روی نود اجرا می شود باشد؛ دو ورودی روی یک سرور (سرور اصلی یا یک نود) با پورت یکسان پذیرفته نمی شوند و پیام خطا نام سرور را می گوید. پورت ارتباط هر نود با پنل (مثلا ۶۲۰۵۰) روی همان نود رزرو است
- `veilon firewall` و `veilon ports` فقط پورت ورودی هایی را باز می کنند که روی سرور اصلی اجرا می شوند

### English

- Manual update check in Settings; the automatic check every 6 hours stays
- Compact one-row update banner, hidden on the Settings page
- The update success notice closes by itself after 10 seconds and stays dismissed for that version
- Inbound ports only need to be unique per server: the same port (e.g. 443) can be used on the main server and by a node-only inbound; two inbounds on one server (the main server or the same node) with the same port are refused, and the error names the server. Each node's agent port (e.g. 62050) is reserved on that node
- `veilon firewall` and `veilon ports` only open ports of inbounds the main server runs

## v0.3.2 (2026-11-10)

### فارسی

- **محل اجرا** در فرم ورودی: هر ورودی روی سرور اصلی یا روی یک یا چند نود اجرا می شود؛ صفحه نودها فقط خود نودها را مدیریت می کند
- لینک های ورودی هایی که روی نود هستند به آدرس همان نود اشاره می کنند (یک لینک برای هر نود)
- محدودیت IP کاربر روی همه سرورها با هم شمرده می شود (سرور اصلی و همه نودها)
- ترافیک به تفکیک سرور در داشبورد و صفحه نودها؛ عدد کارت هر نود همان مصرف شمرده شده کاربران روی آن نود است
- محدودیت سرعت کاربران روی نودها هم اعمال می شود
- پورت ورودی جدید دیگر از پیش پر نمی شود و وارد کردنش لازم است
- حذف ادمین: `veilon admin delete`، و ادمینی که هنوز کاربر دارد حذف نمی شود
- هشدار واضح: پنل را روی سرور نود نصب نکنید
- یادداشت های به روزرسانی در پنجره به روزرسانی تمیز و فقط به زبان پنل نمایش داده می شوند
- منطقه زمانی: نمودار ترافیک و خروجی خط فرمان با منطقه زمانی پنل (با در نظر گرفتن تغییر ساعت)
- کلاینت های IPv6 محلی (link-local) هم در محدودیت IP شمرده می شوند
- رفع مشکلات ظاهری: پرش صفحه داشبورد هنگام بارگذاری و بریده شدن نسخه هسته Xray

**مهم:** برای محدودیت IP و محدودیت سرعت روی نودها، برنامه هر نود را هم به روز کنید: در صفحه نودها نود را باز کنید، **دستور نصب تازه** را بزنید و آن را روی سرور نود اجرا کنید. عدد ترافیک کارت نودها یک بار از صفر شروع می شود.

### English

- **Runs on** in the inbound form: each inbound runs on the main server or on one or more nodes; the Nodes page manages nodes only
- Links of inbounds on nodes use the node's address (one link per node)
- A user's IP limit counts across all servers (main server and every node)
- Traffic by server on the Dashboard and Nodes page; a node card shows the users' counted usage on that node, the same figure
- User speed limits apply on nodes too
- A new inbound's port is no longer pre-filled and is required
- Admin delete: `veilon admin delete`, and an admin who still owns users cannot be deleted
- Clear warning not to install the panel on a node server
- The update dialog shows the release notes cleanly, in the panel language
- Time zone fixes: traffic chart and CLI output use the panel time zone (DST-aware)
- IPv6 link-local clients now count for IP limits
- QA fixes: no Dashboard layout shift on load, Xray core version no longer cut off

**Important:** nodes must update their agent for IP limits and speed limits on nodes: open the node on the Nodes page, choose **New install command** and run it on the node server. Node card traffic totals start again from zero once.
