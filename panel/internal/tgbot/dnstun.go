package tgbot

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

// DNS tunnel inbounds: the records to add, a live check through public
// resolvers and the state of the DNS port (the web inbound sheet shows the
// same).

type dnsRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	ProxyOff bool   `json:"proxy_off"`
	Shared   string `json:"shared"`
}

type dnsOther struct {
	ID     int64  `json:"id"`
	Remark string `json:"remark"`
	Domain string `json:"domain"`
	NSHost string `json:"ns_host"`
}

type dnsCheckItem struct {
	ID     string   `json:"id"`
	OK     bool     `json:"ok"`
	Found  []string `json:"found"`
	Note   string   `json:"note"`
	Detail string   `json:"detail"`
}

type dnsCheck struct {
	OK       bool           `json:"ok"`
	Records  []dnsRecord    `json:"records"`
	Checks   []dnsCheckItem `json:"checks"`
	Zone     string         `json:"zone"`
	Others   []dnsOther     `json:"others"`
	Conflict *dnsOther      `json:"conflict"`
	Suggest  string         `json:"suggest"`
}

// dnsOthers lists the DNS tunnel inbounds (for the wizard's domain step).
func dnsOthers(r *req) []inbound {
	var list, out []inbound
	_ = r.call("GET", "/inbounds", nil, &list)
	for _, ib := range list {
		if inbounds.IsDNSTunnel(ib.Protocol) && ib.Settings.Domain != "" {
			out = append(out, ib)
		}
	}
	return out
}

func dnsTaken(list []inbound) []string {
	var out []string
	for _, ib := range list {
		out = append(out, ib.Settings.Domain)
	}
	return out
}

// dnsTakenText says another inbound uses the domain, suggests a free short
// subdomain and what it needs: its own NS record, the A record is shared.
func dnsTakenText(o inbound, suggest string) string {
	t := Tf("⚠️ ورودی «%s» از دامنه تونل %s استفاده می کند؛ هر تونل DNS زیر دامنه جدای خود را می خواهد.", esc(o.Remark), code(o.Settings.Domain))
	if suggest != "" {
		t += "\n" + Tf("یک زیر دامنه کوتاه دیگر بفرستید، مثلا %s.", code(suggest))
	}
	t += "\n" + Tf("زیر دامنه تازه یک رکورد NS جدا می خواهد که به همان میزبان NS (%s) اشاره کند؛ رکورد A میزبان NS مشترک است و دوباره لازم نیست.", code(o.Settings.NSHost))
	return t
}

type dnsPort struct {
	Port    int    `json:"port"`
	State   string `json:"state"`
	StubOff bool   `json:"stub_off"`
	// CanSwitch: the panel runs as root and may switch the stub itself;
	// else the admin runs StubCommand on the server.
	CanSwitch   bool   `json:"can_switch"`
	StubCommand string `json:"stub_command"`
	Holders     []struct {
		Proto   string `json:"proto"`
		Address string `json:"address"`
		Process string `json:"process"`
	} `json:"holders"`
	Router *struct {
		Mode string `json:"mode"`
	} `json:"router"`
}

// dnsRecordsText says where to add the records and lists them, numbered;
// a record another inbound already needs (same NS host) is marked as
// already added.
func dnsRecordsText(c *dnsCheck) string {
	t := ""
	if c.Zone != "" {
		t += Tf("در DNS دامنه %s (مثلا کلادفلر) دقیقا این رکورد ها را بسازید:", code(c.Zone)) + "\n"
	}
	n := 0
	for _, r := range c.Records {
		if r.Shared != "" {
			t += "✔️ " + code(r.Type) + " " + code(r.Name) + " → " + code(r.Value) +
				Tf(" — از قبل برای ورودی «%s» ساخته شده؛ دوباره لازم نیست.", esc(r.Shared)) + "\n"
			continue
		}
		n++
		t += fa(strconv.Itoa(n)) + ". " + T("نوع ") + code(r.Type) + T("، نام ") + code(r.Name) + T("، مقدار ") + code(r.Value)
		if r.ProxyOff {
			t += T(" (پروکسی خاموش، ابر خاکستری)")
		}
		t += "\n"
	}
	if len(c.Others) > 0 {
		t += T("ℹ️ هر تونل DNS زیر دامنه جدای خود (مثل t، n، s، v) و رکورد NS جدای خود را می خواهد که به همان میزبان NS اشاره کند؛ رکورد A میزبان NS مشترک است.") + "\n"
	}
	if c.Conflict != nil {
		t += Tf("⚠️ این دامنه با دامنه %s ورودی «%s» تداخل دارد.", code(c.Conflict.Domain), esc(c.Conflict.Remark))
		if c.Suggest != "" {
			t += Tf(" دامنه را به یک زیر دامنه دیگر مثل %s تغییر دهید و برایش یک رکورد NS به %s بسازید.", code(c.Suggest), code(c.Conflict.NSHost))
		}
		t += "\n"
	}
	return t
}

func dnsNoteText(n string) string {
	switch n {
	case "missing":
		return T("پیدا نشد")
	case "wrong_value":
		return T("مقدار دیگری دارد")
	case "proxied":
		return T("پروکسی کلادفلر روشن است؛ ابر را خاکستری کنید")
	case "no_parent":
		return T("دامنه اصلی پیدا نشد")
	case "not_listening":
		return T("روتر DNS پنل روی این دامنه گوش نمی دهد (ورودی خاموش است یا پورت آزاد نیست)")
	case "no_answer":
		return T("پرسش از ریزالور های عمومی به سرور نرسید")
	}
	return T("خطا")
}

func dnsCheckLabel(id string) string {
	switch id {
	case "ns_a":
		return T("رکورد A میزبان NS")
	case "ns_aaaa":
		return T("رکورد AAAA میزبان NS")
	case "ns":
		return T("رکورد NS دامنه تونل")
	case "reach":
		return T("رسیدن پرسش ها به سرور")
	}
	return id
}

func dnsPortText(p *dnsPort) string {
	switch p.State {
	case "veilon":
		return Tf("✅ پورت %s دست روتر DNS پنل است.", fa(strconv.Itoa(p.Port)))
	case "free":
		return Tf("✅ پورت %s آزاد است.", fa(strconv.Itoa(p.Port)))
	case "stub":
		return Tf("ℹ️ روی پورت %s فقط شنونده محلی systemd-resolved (127.0.0.53) است؛ پنل روی آدرس های خود سرور گوش می دهد. می توانید آن را خاموش کنید.", fa(strconv.Itoa(p.Port)))
	}
	who := []string{}
	for _, h := range p.Holders {
		s := h.Proto + " " + h.Address
		if h.Process != "" {
			s += " (" + h.Process + ")"
		}
		who = append(who, s)
	}
	return Tf("❌ پورت %s دست برنامه دیگری است: %s", fa(strconv.Itoa(p.Port)), esc(strings.Join(who, "، ")))
}

func init() {
	// idns <inbound id>: records, port and the live check.
	on("idns", func(r *req, a []string) {
		id := argInt(a, 0)
		var ib inbound
		if err := r.call("GET", fmt.Sprintf("/inbounds/%d", id), nil, &ib); err != nil {
			r.fail(err, "il")
			return
		}
		if r.note == "" {
			r.toast(T("⏳ بررسی رکورد ها…"))
		}
		q := url.Values{"domain": {ib.Settings.Domain}, "ns_host": {ib.Settings.NSHost}, "inbound_id": {strconv.FormatInt(id, 10)}}
		var c dnsCheck
		if err := r.call("GET", "/dns-tunnel/check?"+q.Encode(), nil, &c); err != nil {
			r.fail(err, cbd("iv", id))
			return
		}
		var p dnsPort
		_ = r.call("GET", fmt.Sprintf("/dns-tunnel/port?port=%d", ib.Port), nil, &p)
		t := header("🧭", T("رکورد های DNS ")+esc(ib.Remark))
		t += dnsRecordsText(&c) + "\n"
		for _, it := range c.Checks {
			mark := "✅"
			line := dnsCheckLabel(it.ID)
			if !it.OK {
				mark = "❌"
				line += ": " + dnsNoteText(it.Note)
			}
			if len(it.Found) > 0 && it.ID != "reach" {
				line += T(" · پاسخ: ") + code(strings.Join(it.Found, ", "))
			}
			t += mark + " " + line + "\n"
		}
		if p.State != "" {
			t += "\n" + dnsPortText(&p) + "\n"
			if !p.CanSwitch && p.StubCommand != "" {
				if p.StubOff {
					t += T("شنونده محلی خاموش است. برای روشن کردن دوباره، روی سرور اجرا کنید: ") + code(p.StubCommand) + "\n"
				} else if p.State == "stub" {
					t += T("پنل بدون root اجرا می شود و خودش نمی تواند شنونده محلی را خاموش کند (اختیاری است: تونل کنار آن هم کار می کند). برای خاموش کردن، روی سرور اجرا کنید: ") + code(p.StubCommand) + "\n"
				}
			}
		}
		if !c.OK {
			t += "\n" + T("تغییر رکورد ها ممکن است چند دقیقه تا چند ساعت طول بکشد تا همه جا دیده شود.")
		}
		kb := Keyboard{{btn(T("🔄 بررسی دوباره"), "idns", id)}}
		if p.State == "stub" && !p.StubOff && p.CanSwitch {
			kb = append(kb, []Button{btn(T("🔧 خاموش کردن شنونده محلی systemd-resolved"), "idnsoff", id)})
		}
		kb = append(kb, nav(cbd("iv", id)))
		r.show(view{text: t, kb: kb})
	})
	on("idnsoff", func(r *req, a []string) {
		id := argInt(a, 0)
		confirm(r, T("خاموش کردن شنونده محلی"),
			T("پنل یک فایل drop-in برای systemd-resolved می نویسد (DNSStubListener=no)، /etc/resolv.conf را به فهرست ریزالور های واقعی سرور می برد و systemd-resolved را دوباره راه اندازی می کند. اگر سرور بعد از آن نتواند نامی را پیدا کند، همه چیز برگردانده می شود. ادامه می دهید؟"),
			cbd("idnsoffy", id), cbd("idns", id))
	})
	on("idnsoffy", func(r *req, a []string) {
		id := argInt(a, 0)
		r.toast("⏳")
		if err := r.call("POST", "/dns-tunnel/stub", map[string]string{"action": "disable"}, nil); err != nil {
			r.fail(err, cbd("idns", id))
			return
		}
		r.note = T("✅ شنونده محلی خاموش شد و نام یابی سرور کار می کند.")
		routes["idns"](r, a)
	})
}

// dnsInboundText is the DNS part of an inbound's screen.
func dnsInboundText(ib *inbound) string {
	if !inbounds.IsDNSTunnel(ib.Protocol) {
		return ""
	}
	t := T("🧭 دامنه تونل: ") + code(ib.Settings.Domain) + T(" · NS: ") + code(ib.Settings.NSHost) + "\n"
	if ib.Settings.PublicKey != "" {
		t += T("🔑 کلید عمومی: ") + code(ib.Settings.PublicKey) + "\n"
	}
	t += T("👥 کاربران با نام کاربری و رمز خود (SOCKS5 درون تونل) وصل می شوند و مصرف هر کاربر جدا شمرده می شود؛ IP کاربر دیده نمی شود (ریزالور به جای او می پرسد)، پس محدودیت IP اعمال نمی شود.") + "\n"
	return t
}
