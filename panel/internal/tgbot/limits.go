package tgbot

import "github.com/veilonhq/veilon/panel/internal/inbounds"

// limitText is one protocol limit (inbounds.Limits ids) in plain words.
func limitText(id string) string {
	switch id {
	case "no_speed_limit":
		return T("محدودیت سرعت کاربر اعمال نمی شود.")
	case "h3_counted_late":
		return T("روی HTTP/3 ترافیک وقتی اتصال بسته شود شمرده می شود؛ سقف حجم ممکن است دیر عمل کند.")
	case "ipv4_only":
		return T("فقط روی IPv4 گوش می دهد، مگر آدرس شنود را :: بگذارید.")
	case "tcp_only":
		return T("فعلا فقط TCP؛ UDP بعدا اضافه می شود.")
	case "no_share_link":
		return T("لینک اشتراک گذاری ندارد؛ فقط از اشتراک Clash.")
	case "no_client_ip":
		return T("IP واقعی کاربر دیده نمی شود؛ محدودیت IP، لاگ IP و مسدود کردن IP کار نمی کنند.")
	case "client_slipnet":
		return T("کلاینت: فقط اپ یا CLI برنامه SlipNet.")
	case "client_slipnet_slipstream":
		return T("کلاینت: اپ یا CLI برنامه SlipNet، یا slipstream-client.")
	case "slow":
		return T("در مقایسه با پروتکل های معمولی کند است.")
	case "needs_ns":
		return T("دامنه ای با رکورد NS لازم است، پورت UDP 53 باید باز باشد و پروکسی کلادفلر برای میزبان NS خاموش باشد.")
	case "port53":
		return T("پنل خودش روی پورت 53 گوش می دهد و root لازم نیست. اگر شنونده محلی systemd-resolved روی سرور باشد، تونل کنار آن هم کار می کند؛ برای خاموش کردنش روی سرور اجرا کنید: sudo veilon dns-stub off")
	case "main_only":
		return T("فقط روی سرور اصلی؛ روی نود ها اجرا نمی شود.")
	}
	return id
}

// limitsBlock lists what an inbound of the protocol cannot do ("" when
// nothing), refined by its listen address and TrustTunnel HTTP version.
func limitsBlock(protocol, listen, upstream string) string {
	l := inbounds.LimitsFor(protocol, listen, upstream)
	if len(l) == 0 {
		return ""
	}
	t := T("🚧 <b>محدودیت های این پروتکل</b>") + "\n"
	for _, id := range l {
		t += "• " + esc(limitText(id)) + "\n"
	}
	return t
}
