package tgbot

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Tunnels: list with state and traffic, detail (protocol, servers, ports,
// per-port traffic, last 30 days), and on/off, restart and delete. New
// tunnels are made in the web panel (a long form with many protocol
// options; the bot says so).

const (
	tunnelsPerPage = 8
	// tunnelFwdShown caps the ports listed on the detail screen (a
	// Telegram message holds 4096 characters).
	tunnelFwdShown = 20
)

type tunnelFwd struct {
	Listen     int    `json:"listen"`
	Target     string `json:"target"`
	TargetPort int    `json:"target_port"`
	Proto      string `json:"proto"`
	InboundID  int64  `json:"inbound_id"`
	RealIP     bool   `json:"real_ip"`
}

type tunnelFwdTraffic struct {
	Listen int    `json:"listen"`
	Proto  string `json:"proto"`
	Up     int64  `json:"up"`
	Down   int64  `json:"down"`
}

type tunnelSide struct {
	Running   bool   `json:"running"`
	Error     string `json:"error"`
	Version   string `json:"version"`
	Counted   bool   `json:"counted"`
	CountErr  string `json:"count_error"`
	ProbeErr  string `json:"probe_error"`
	CheckedAt string `json:"checked_at"`
}

type tunnelRow struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	EntryNodeID int64  `json:"entry_node_id"`
	ExitNodeID  int64  `json:"exit_node_id"`
	EntryName   string `json:"entry_name"`
	ExitName    string `json:"exit_name"`
	ControlPort int    `json:"control_port"`
	Options     struct {
		Transport string `json:"transport"`
		Mode      string `json:"mode"`
	} `json:"options"`
	Forwards []tunnelFwd `json:"forwards"`
	Inbounds []struct {
		ID         int64  `json:"id"`
		Remark     string `json:"remark"`
		Port       int    `json:"port"`
		TunnelPort int    `json:"tunnel_port"`
		RealIP     bool   `json:"real_ip"`
	} `json:"inbounds"`
	Enabled bool `json:"enabled"`
	Status  struct {
		State       string      `json:"state"`
		LatencyMS   int64       `json:"latency_ms"`
		Error       string      `json:"error"`
		Entry       *tunnelSide `json:"entry"`
		Exit        *tunnelSide `json:"exit"`
		NeedsUpdate []string    `json:"needs_update"`
	} `json:"status"`
	Traffic struct {
		Up       int64              `json:"up"`
		Down     int64              `json:"down"`
		Forwards []tunnelFwdTraffic `json:"forwards"`
	} `json:"traffic"`
}

type tunnelHistory struct {
	Points []struct {
		T    time.Time `json:"t"`
		Up   int64     `json:"up"`
		Down int64     `json:"down"`
	} `json:"points"`
	Up       int64              `json:"up"`
	Down     int64              `json:"down"`
	Forwards []tunnelFwdTraffic `json:"forwards"`
}

var tunnelProtoNames = map[string]string{
	"backhaul": "Backhaul", "rathole": "Rathole", "gost": "GOST", "xray_reverse": "Xray reverse",
	"frp": "frp", "chisel": "Chisel", "hysteria2": "Hysteria 2", "tuic": "TUIC", "kcptun": "kcptun",
	"udp2raw": "udp2raw", "ssh": "SSH",
}

func tunnelProto(t *tunnelRow) string {
	p := tunnelProtoNames[t.Protocol]
	if p == "" {
		p = t.Protocol
	}
	switch {
	case t.Protocol == "gost" && t.Options.Mode == "forward":
		p += " · forward"
	case t.Protocol == "ssh":
	case t.Options.Transport != "":
		p += " · " + t.Options.Transport
	}
	return p
}

// tunnelBadge is a tunnel's state at a glance in lists.
func tunnelBadge(t *tunnelRow) string {
	switch t.Status.State {
	case "up":
		return "🟢"
	case "disabled":
		return "⛔️"
	case "needs_update":
		return "🟡"
	case "starting":
		return "⏳"
	case "offline":
		return "🟠"
	default:
		return "🔴"
	}
}

func tunnelStateText(t *tunnelRow) string {
	switch t.Status.State {
	case "up":
		return T("🟢 وصل") + " · ⏱ " + faInt(t.Status.LatencyMS) + " ms"
	case "disabled":
		return T("⛔️ خاموش")
	case "needs_update":
		return T("🟡 نیاز به بروزرسانی نود")
	case "starting":
		return T("⏳ در حال راه اندازی")
	case "offline":
		return T("🟠 یکی از سرور ها در دسترس نیست")
	default:
		return T("🔴 قطع")
	}
}

// tunnelServer names a tunnel end (the main server in the admin's
// language).
func tunnelServer(id int64, name string) string {
	if id == 0 {
		return T("سرور اصلی")
	}
	return esc(name)
}

// traffic writes "↓ down · ↑ up" (down = to the clients).
func traffic(down, up int64) string { return "↓ " + size(down) + " · ↑ " + size(up) }

func init() {
	on("tl", tunnelsList)
	on("tv", tunnelView)
	on("tt", tunnelToggle)
	on("tty", tunnelToggleDo)
	on("tr", func(r *req, a []string) {
		id := argInt(a, 0)
		t, err := r.tunnel(id)
		if err != nil {
			r.fail(err, "tl")
			return
		}
		confirm(r, T("شروع دوباره تانل"),
			T("هر دو سر تانل <b>")+esc(t.Name)+T("</b> از نو راه اندازی شوند؟\nاتصال های باز چند ثانیه قطع می شوند."),
			cbd("try", id), cbd("tv", id))
	})
	on("try", func(r *req, a []string) {
		id := argInt(a, 0)
		r.progress(T("در حال شروع دوباره تانل"))
		if err := r.call("POST", fmt.Sprintf("/tunnels/%d/restart", id), nil, nil); err != nil {
			r.fail(err, cbd("tv", id))
			return
		}
		r.toast(T("🔄 تانل از نو شروع شد"))
		tunnelView(r, []string{strconv.FormatInt(id, 10)})
	})
	on("td", func(r *req, a []string) {
		id := argInt(a, 0)
		t, err := r.tunnel(id)
		if err != nil {
			r.fail(err, "tl")
			return
		}
		if len(t.Inbounds) > 0 {
			// The panel refuses it: say why and what to do first.
			var names []string
			for _, ib := range t.Inbounds {
				names = append(names, esc(ib.Remark))
			}
			r.show(view{text: header("⚠️", T("حذف تانل")) + T("این تانل به این ورودی ها سرویس می دهد و تا وقتی روی تانل هستند حذف نمی شود: ") +
				strings.Join(names, T("، ")) + T("\n\nاول در ویرایش هر ورودی، تانل را بردارید."), kb: Keyboard{nav(cbd("tv", id))}})
			return
		}
		confirm(r, T("حذف تانل"), T("تانل <b>")+esc(t.Name)+T("</b> حذف شود؟ هر دو سر تانل خاموش می شوند و پورت هایش آزاد می شوند. این کار برگشت ندارد."),
			cbd("tdy", id), cbd("tv", id))
	})
	on("tdy", func(r *req, a []string) {
		id := argInt(a, 0)
		r.progress(T("در حال حذف تانل"))
		if err := r.call("DELETE", fmt.Sprintf("/tunnels/%d", id), nil, nil); err != nil {
			r.fail(err, cbd("tv", id))
			return
		}
		r.toast(T("🗑 حذف شد"))
		tunnelsList(r, nil)
	})
}

func (r *req) tunnel(id int64) (*tunnelRow, error) {
	var t tunnelRow
	if err := r.call("GET", fmt.Sprintf("/tunnels/%d", id), nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func tunnelsList(r *req, a []string) {
	page := int(argInt(a, 0))
	if page < 1 {
		page = 1
	}
	var ts []tunnelRow
	if err := r.call("GET", "/tunnels", nil, &ts); err != nil {
		r.fail(err, "home")
		return
	}
	pages := (len(ts) + tunnelsPerPage - 1) / tunnelsPerPage
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	var up, down, upd int
	var tUp, tDown int64
	for i := range ts {
		switch ts[i].Status.State {
		case "up":
			up++
		case "disabled":
		case "needs_update":
			upd++
		default:
			down++
		}
		tUp += ts[i].Traffic.Up
		tDown += ts[i].Traffic.Down
	}
	text := header("🚇", T("تانل ها")) + T("تعداد: <b>") + faInt(len(ts)) + "</b>"
	if len(ts) > 0 {
		text += fmt.Sprintf("   🟢 %s   🔴 %s", faInt(up), faInt(down))
		if upd > 0 {
			text += "   🟡 " + faInt(upd)
		}
		text += "\n" + T("ترافیک کل: ") + traffic(tDown, tUp) + "\n"
		text += T("\n🟢 وصل · 🔴 قطع · 🟠 سرور در دسترس نیست · 🟡 نیاز به بروزرسانی نود · ⛔️ خاموش")
	} else {
		text += "\n" + T("\nهنوز تانلی ساخته نشده است. تانل دو سرور (اصلی یا نود ها) را به هم وصل می کند.")
	}
	text += "\n" + T("ℹ️ تانل تازه را از پنل وب بسازید.")
	kb := Keyboard{}
	from := (page - 1) * tunnelsPerPage
	for i := from; i < len(ts) && i < from+tunnelsPerPage; i++ {
		t := &ts[i]
		kb = append(kb, []Button{btn(fmt.Sprintf("%s %s · %s", tunnelBadge(t), cut(t.Name, 18), traffic(t.Traffic.Down, t.Traffic.Up)), "tv", t.ID)})
	}
	if p := pager("tl", page, pages); p != nil {
		kb = append(kb, p)
	}
	kb = append(kb, []Button{btn(T("🔄 تازه کردن"), "tl", page)}, nav("home"))
	r.show(view{text: text, kb: kb})
}

func tunnelText(t *tunnelRow, h *tunnelHistory, r *req) string {
	s := header("🚇", t.Name)
	s += T("وضعیت: ") + tunnelStateText(t) + "\n"
	s += T("پروتکل: ") + code(tunnelProto(t)) + "\n"
	s += T("مسیر: ") + "<b>" + tunnelServer(t.EntryNodeID, t.EntryName) + "</b> ➜ <b>" + tunnelServer(t.ExitNodeID, t.ExitName) + "</b>" + T(" (کاربران به سرور اول وصل می شوند)") + "\n"
	if t.ControlPort > 0 {
		s += T("پورت تانل: ") + code(strconv.Itoa(t.ControlPort)) + "\n"
	}
	if name, ok := strings.CutSuffix(t.Status.Error, " is not reachable"); ok && t.Status.State == "offline" {
		s += T("⚠️ در دسترس نیست: ") + esc(name) + "\n"
	} else if t.Status.Error != "" && t.Status.State != "up" {
		s += "⚠️ " + esc(cut(t.Status.Error, 300)) + "\n"
	}
	if len(t.Status.NeedsUpdate) > 0 {
		s += T("⚠️ این سرور ها باید بروزرسانی شوند تا تانل اجرا شود: ") + esc(strings.Join(t.Status.NeedsUpdate, ", ")) + "\n"
	}
	s += "\n" + T("📊 ترافیک کل: ") + traffic(t.Traffic.Down, t.Traffic.Up) + "\n"
	if h != nil {
		s += T("📅 ۳۰ روز اخیر: ") + traffic(h.Down, h.Up)
		var best time.Time
		var bestN int64
		active := 0
		for _, p := range h.Points {
			if p.Up+p.Down > 0 {
				active++
			}
			if p.Up+p.Down > bestN {
				best, bestN = p.T, p.Up+p.Down
			}
		}
		if bestN > 0 {
			s += "\n" + Tf("روز های با ترافیک: %s · پرکارترین روز: %s (%s)", faInt(active), jday(best, r.b.loc()), size(bestN))
		}
		s += "\n"
	}
	if t.Status.Entry != nil && !t.Status.Entry.Counted && t.Enabled {
		s += T("ℹ️ ترافیک روی سرور ورودی شمرده نمی شود (nftables در دسترس نیست).") + "\n"
	}
	all := map[string]tunnelFwdTraffic{}
	for _, f := range t.Traffic.Forwards {
		all[fmt.Sprintf("%d/%s", f.Listen, f.Proto)] = f
	}
	month := map[string]tunnelFwdTraffic{}
	if h != nil {
		for _, f := range h.Forwards {
			month[fmt.Sprintf("%d/%s", f.Listen, f.Proto)] = f
		}
	}
	ibName := map[int64]string{}
	for _, ib := range t.Inbounds {
		ibName[ib.ID] = ib.Remark
	}
	if len(t.Forwards) == 0 {
		s += "\n" + T("پورتی روی این تانل نیست.") + "\n"
	} else {
		s += "\n" + T("🔌 پورت ها (کل / ۳۰ روز):") + "\n"
		for i, f := range t.Forwards {
			if i == tunnelFwdShown {
				s += Tf("… و %s پورت دیگر (در پنل وب)", faInt(len(t.Forwards)-tunnelFwdShown)) + "\n"
				break
			}
			target := f.Target
			if target == "" {
				target = "127.0.0.1"
			}
			s += "• " + code(fmt.Sprintf("%d/%s", f.Listen, f.Proto)) + " ➜ " + code(fmt.Sprintf("%s:%d", target, f.TargetPort))
			if f.InboundID > 0 {
				s += T(" · ورودی ") + esc(cut(ibName[f.InboundID], 24))
				if f.RealIP {
					s += T(" · IP واقعی")
				}
			}
			k := fmt.Sprintf("%d/%s", f.Listen, f.Proto)
			s += "\n   " + traffic(all[k].Down, all[k].Up)
			if h != nil {
				s += "  |  " + traffic(month[k].Down, month[k].Up)
			}
			s += "\n"
		}
	}
	return s
}

func tunnelView(r *req, a []string) {
	id := argInt(a, 0)
	t, err := r.tunnel(id)
	if err != nil {
		r.fail(err, "tl")
		return
	}
	var h tunnelHistory
	hp := &h
	if err := r.call("GET", fmt.Sprintf("/tunnels/%d/traffic?days=30", id), nil, &h); err != nil {
		hp = nil
	}
	toggle := btn(T("⛔️ خاموش کردن"), "tt", id)
	if !t.Enabled {
		toggle = btn(T("✅ روشن کردن"), "tt", id)
	}
	kb := Keyboard{{toggle, btn(T("🔄 تازه کردن"), "tv", id)}}
	row := []Button{}
	if t.Enabled {
		row = append(row, btn(T("🔁 شروع دوباره"), "tr", id))
	}
	row = append(row, btn(T("🗑 حذف"), "td", id))
	kb = append(kb, row, nav("tl"))
	r.show(view{text: tunnelText(t, hp, r), kb: kb})
}

// tunnelToggle turns a tunnel on at once; turning one off that serves
// inbounds asks first (their users lose the connection).
func tunnelToggle(r *req, a []string) {
	id := argInt(a, 0)
	t, err := r.tunnel(id)
	if err != nil {
		r.fail(err, "tl")
		return
	}
	if t.Enabled && len(t.Inbounds) > 0 {
		confirm(r, T("خاموش کردن تانل"), T("تانل <b>")+esc(t.Name)+"</b>"+Tf(" به %s ورودی سرویس می دهد. با خاموش شدن آن، کاربران این ورودی ها وصل نمی شوند. خاموش شود؟", faInt(len(t.Inbounds))),
			cbd("tty", id, 0), cbd("tv", id))
		return
	}
	want := 1
	if t.Enabled {
		want = 0
	}
	tunnelToggleDo(r, []string{strconv.FormatInt(id, 10), strconv.Itoa(want)})
}

func tunnelToggleDo(r *req, a []string) {
	id := argInt(a, 0)
	enable := argInt(a, 1) == 1
	r.toast("⏳")
	if err := r.call("PATCH", fmt.Sprintf("/tunnels/%d", id), map[string]any{"enabled": enable}, nil); err != nil {
		r.fail(err, cbd("tv", id))
		return
	}
	tunnelView(r, []string{strconv.FormatInt(id, 10)})
}
