package tgbot

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

// Port check (POST /inbounds/port-check), the same check as the web
// wizard's "Check port" button, without the browser step: the bot shows
// whether the port is free on the server and whether a node agent or, for
// DNS tunnels, a public resolver reached it from outside.

type pcResp struct {
	Port   int    `json:"port"`
	TCP    bool   `json:"tcp"`
	UDP    bool   `json:"udp"`
	Status string `json:"status"`
	Local  struct {
		State    string `json:"state"`
		Other    string `json:"other"`
		Server   string `json:"server"`
		NodeName string `json:"node_name"`
		Process  string `json:"process"`
		Proto    string `json:"proto"`
	} `json:"local"`
	External struct {
		TCP   string `json:"tcp"`
		UDP   string `json:"udp"`
		Nodes []struct {
			Name string `json:"name"`
			TCP  string `json:"tcp"`
			UDP  string `json:"udp"`
		} `json:"nodes"`
	} `json:"external"`
	DNS *struct {
		Result    string `json:"result"`
		Arrived   int    `json:"arrived"`
		Error     string `json:"error"`
		Resolvers []struct {
			Resolver string `json:"resolver"`
			OK       bool   `json:"ok"`
			Note     string `json:"note"`
		} `json:"resolvers"`
	} `json:"dns"`
	Hints []string `json:"hints"`
}

func pcStatusText(s string) string {
	switch s {
	case "open":
		return T("🟢 پورت آزاد است و از بیرون باز است")
	case "partial":
		return T("🟡 پورت آزاد است؛ بخشی از بیرون تایید شد")
	case "busy":
		return T("🔴 پورت گرفته شده است")
	case "blocked":
		return T("🔴 از بیرون در دسترس نیست")
	}
	return T("🟡 روی سرور آزاد است؛ دسترسی از بیرون تایید نشد")
}

func pcExtWord(s string) string {
	switch s {
	case "open":
		return T("باز")
	case "closed":
		return T("بسته")
	case "pending":
		return T("در حال بررسی")
	}
	return T("بررسی نشد")
}

func pcLocalText(r *pcResp) string {
	server := T("سرور اصلی")
	if r.Local.Server == "node" {
		server = T("نود ") + esc(r.Local.NodeName)
	}
	proto := strings.ToUpper(r.Local.Proto)
	if proto == "" {
		var ps []string
		if r.TCP {
			ps = append(ps, "TCP")
		}
		if r.UDP {
			ps = append(ps, "UDP")
		}
		proto = strings.Join(ps, " + ")
	}
	switch r.Local.State {
	case "free":
		return Tf("روی سرور اصلی برای %s آزاد است.", proto)
	case "own":
		return T("پورت خود همین ورودی است.")
	case "dns_shared":
		return T("روتر DNS پنل روی این پورت است؛ تونل های DNS آن را با هم استفاده می کنند.")
	case "stub":
		return T("فقط stub محلی systemd-resolved (127.0.0.53) روی پورت است؛ مشکلی نیست.")
	case "privileged":
		return T("پنل اجازه باز کردن این پورت را برای آزمایش ندارد؛ فقط بررسی محلی انجام شد.")
	case "nodes_only":
		return T("این ورودی فقط روی نودها اجرا می شود؛ روی خود نود آزمایش نمی شود.")
	case "tunneled":
		return T("کاربران از راه تونل وصل می شوند؛ پورت ورودی تونل را در بخش تونل ها ببینید.")
	case "inbound":
		return Tf("ورودی «%s» روی %s از این پورت استفاده می کند.", esc(r.Local.Other), server)
	case "reserved":
		return T("این پورت برای پنل رزرو است (پورت پنل یا API هسته ها).")
	case "tunnel":
		return Tf("تونل «%s» روی %s از این پورت استفاده می کند.", esc(r.Local.Other), server)
	case "node_port":
		return Tf("پورت ارتباط پنل با %s است.", server)
	case "domain_taken":
		return Tf("ورودی «%s» از همین دامنه تونل یا دامنه هم پوشان استفاده می کند.", esc(r.Local.Other))
	case "process":
		who := esc(r.Local.Process)
		if who == "" {
			who = T("نامشخص (پنل بدون root نام برنامه را نمی بیند)")
		}
		return Tf("برنامه دیگری روی این پورت (%s) گوش می دهد: %s", proto, who)
	}
	return ""
}

func pcDNSText(res string) string {
	switch res {
	case "open":
		return T("یک DNS عمومی پاسخ این سرور را گرفت: رکوردها درست اند و UDP 53 از بیرون باز است.")
	case "tcp_only":
		return T("یک DNS عمومی فقط پس از رفتن به TCP پاسخ گرفت: UDP 53 بسته است و TCP 53 باز است. تونل های DNS به UDP 53 نیاز دارند؛ آن را در فایروال باز کنید.")
	case "records":
		return T("رکوردهای DNS هنوز درست نیستند (یا هنوز پخش نشده اند) و هیچ پرسشی به سرور نرسید.")
	case "blocked":
		return T("رکوردها درست اند ولی هیچ پرسشی به سرور نرسید: UDP 53 از بیرون بسته است.")
	case "answer_lost":
		return T("پرسش ها به سرور رسیدند ولی پاسخ ها برنگشتند؛ ترافیک خروجی UDP را بررسی کنید.")
	case "not_53":
		return T("سرورهای DNS عمومی فقط پورت 53 را می پرسند؛ آزمایش کامل فقط روی پورت 53 ممکن است.")
	case "no_domain":
		return T("برای آزمایش کامل از بیرون، دامنه تونل را وارد کنید.")
	}
	return T("آزمایش DNS انجام نشد.")
}

func pcHintText(h string, r *pcResp) string {
	switch h {
	case "free_port":
		return T("پورت دیگری انتخاب کنید یا برنامه ای که آن را گرفته متوقف کنید.")
	case "firewall":
		return T("پورت را در فایروال ارائه دهنده سرور (Security group یا Cloud firewall) باز کنید.")
	case "ufw":
		cmd := "sudo ufw allow " + strconv.Itoa(r.Port)
		if !(r.TCP && r.UDP) {
			if r.UDP {
				cmd += "/udp"
			} else {
				cmd += "/tcp"
			}
		}
		return T("اگر ufw روی سرور فعال است، این دستور را اجرا کنید: ") + code(cmd)
	case "udp_unverified":
		return T("UDP از بیرون آزمایش نشد: برای آن یک نود با نسخه تازه لازم است.")
	case "no_prober":
		return T("هیچ نودی برای آزمایش از بیرون نیست؛ در پنل وب، مرورگر شما TCP را هم امتحان می کند.")
	case "own_port":
		return T("روی پورت خود ورودی فقط اتصال TCP از یک نود آزمایش می شود.")
	case "dns_records":
		return T("رکوردهای مرحله DNS را اضافه کنید و چند دقیقه صبر کنید.")
	case "dns_stub", "dns_stub_ok":
		return T("برای خاموش کردن stub روی سرور اجرا کنید: ") + code("sudo veilon dns-stub off")
	}
	return ""
}

// portCheckText renders a port check result.
func portCheckText(r *pcResp) string {
	t := "🔎 <b>" + T("بررسی پورت") + "</b> " + code(strconv.Itoa(r.Port)) + "\n"
	t += pcStatusText(r.Status) + "\n"
	if l := pcLocalText(r); l != "" {
		t += l + "\n"
	}
	if r.DNS != nil && r.DNS.Result != "" {
		t += pcDNSText(r.DNS.Result) + "\n"
		for _, x := range r.DNS.Resolvers {
			st := T("پاسخ درست")
			if !x.OK {
				st = T("بدون پاسخ درست") + " (" + esc(x.Note) + ")"
			}
			t += "• " + code(x.Resolver) + ": " + st + "\n"
		}
	} else if r.Status != "busy" {
		if r.TCP {
			t += "TCP: " + pcExtWord(r.External.TCP) + "\n"
		}
		if r.UDP {
			t += "UDP: " + pcExtWord(r.External.UDP) + "\n"
		}
		for _, n := range r.External.Nodes {
			var ps []string
			if n.TCP != "" {
				ps = append(ps, "TCP "+pcExtWord(n.TCP))
			}
			if n.UDP != "" {
				ps = append(ps, "UDP "+pcExtWord(n.UDP))
			}
			t += "• " + T("از نود ") + esc(n.Name) + ": " + strings.Join(ps, " · ") + "\n"
		}
	}
	for _, h := range r.Hints {
		if s := pcHintText(h, r); s != "" {
			t += "💡 " + s + "\n"
		}
	}
	return t
}

// runPortCheck sends body (an inbound draft) to the port check.
func runPortCheck(r *req, body map[string]any, inboundID int64) (string, error) {
	body["inbound_id"] = inboundID
	body["browser"] = false
	var out pcResp
	if err := r.call("POST", "/inbounds/port-check", body, &out); err != nil {
		return "", err
	}
	return portCheckText(&out), nil
}

func init() {
	// From the inbound screen.
	on("ipk", func(r *req, a []string) {
		id := argInt(a, 0)
		back := cbd("iv", id)
		var body map[string]any
		if err := r.call("GET", fmt.Sprintf("/inbounds/%d", id), nil, &body); err != nil {
			r.fail(err, "il")
			return
		}
		r.progress(T("در حال بررسی پورت"))
		t, err := runPortCheck(r, body, id)
		if err != nil {
			r.fail(err, back)
			return
		}
		r.show(view{text: t, kb: Keyboard{{btn(T("🔁 دوباره"), "ipk", id)}, nav(back)}})
	})
	// From the wizard's review.
	on("wzp", func(r *req, _ []string) {
		w := wizLoad(r)
		if w == nil {
			inboundsList(r, nil)
			return
		}
		if w.Cur != "" || !inbounds.HasPort(w.p()) {
			wizDraw(r, w, "")
			return
		}
		r.progress(T("در حال بررسی پورت"))
		t, err := runPortCheck(r, wizBody(w), w.Edit)
		if err != nil {
			r.fail(err, "wz")
			return
		}
		wizReview(r, w, t)
	})
}
