package tgbot

import (
	"fmt"

	"github.com/veilonhq/veilon/panel/internal/db"
)

// Adult content filter: the panel-wide switch (PATCH /settings
// adult_block), each group's and each user's own inherit / on / off
// (PATCH /groups/{id}, PATCH /users/{id} adult_filter). The user's own
// setting wins over the group's, which wins over the panel-wide one.

var adultLabel = map[string]string{
	"inherit": T("ارث بری"),
	"on":      T("روشن"),
	"off":     T("خاموش"),
}

var adultModes = []string{"inherit", "on", "off"}

func adultMode(v string) string {
	if _, ok := adultLabel[v]; ok {
		return v
	}
	return "inherit"
}

// adultPick marks the current mode on a row of three buttons.
func adultPick(cur, key string, id int64) []Button {
	var row []Button
	for _, m := range adultModes {
		mark := "▫️ "
		if m == cur {
			mark = "✅ "
		}
		row = append(row, btn(mark+adultLabel[m], key, id, m))
	}
	return row
}

var adultWGNote = T("ℹ️ در WireGuard و AmneziaWG فقط DNS خانواده کلادفلر در کانفیگ گذاشته می شود و اگر کاربر DNS دیگری بگذارد، دور زده می شود.")

func init() {
	on("afg", adultView)
	on("aft", func(r *req, _ []string) {
		var st db.Settings
		if err := r.call("GET", "/settings", nil, &st); err != nil {
			r.fail(err, "afg")
			return
		}
		if err := r.call("PATCH", "/settings", map[string]any{"adult_block": !st.AdultBlock}, nil); err != nil {
			r.fail(err, "afg")
			return
		}
		r.toast(T("✅ ذخیره شد"))
		adultView(r, nil)
	})
	on("afp", func(r *req, a []string) {
		id, m := argInt(a, 0), adultMode(argStr(a, 1))
		if err := r.call("PATCH", fmt.Sprintf("/groups/%d", id), map[string]any{"adult_filter": m}, nil); err != nil {
			r.fail(err, "afg")
			return
		}
		r.toast(T("✅ ذخیره شد"))
		adultView(r, nil)
	})
	on("uaf", userAdultView)
	on("uafs", func(r *req, a []string) {
		userPatch(r, argInt(a, 0), map[string]any{"adult_filter": adultMode(argStr(a, 1))}, "ue")
	})
}

// adultView: the panel-wide switch and every group's setting.
func adultView(r *req, _ []string) {
	var st db.Settings
	if err := r.call("GET", "/settings", nil, &st); err != nil {
		r.fail(err, "ps")
		return
	}
	var gs []struct {
		ID          int64  `json:"id"`
		Name        string `json:"name"`
		AdultFilter string `json:"adult_filter"`
	}
	if err := r.call("GET", "/groups", nil, &gs); err != nil {
		r.fail(err, "ps")
		return
	}
	t := header("🔞", T("فیلتر محتوای بزرگسالان"))
	t += onOff(st.AdultBlock) + T(" برای همه کاربران (تنظیم کلی)\n")
	t += T("تنظیم خود کاربر بر گروه، و گروه بر تنظیم کلی مقدم است. ارث بری یعنی تنظیم سطح بالاتر.\n")
	kb := Keyboard{{btn(onOff(st.AdultBlock)+T(" تنظیم کلی"), "aft")}}
	if len(gs) > 0 {
		t += T("\n<b>گروه ها</b>\n")
	}
	for _, g := range gs {
		m := adultMode(g.AdultFilter)
		t += "🏷 " + esc(cut(g.Name, 32)) + ": " + adultLabel[m] + "\n"
		kb = append(kb, []Button{btn("🏷 "+cut(g.Name, 20), "noop")}, adultPick(m, "afp", g.ID))
	}
	t += "\n" + adultWGNote
	kb = append(kb, nav("ps"))
	r.show(view{text: t, kb: kb})
}

// userAdultView: one user's own inherit / on / off.
func userAdultView(r *req, a []string) {
	id := argInt(a, 0)
	u, err := r.getUser(id)
	if err != nil {
		r.fail(err, "ul:1")
		return
	}
	m := adultMode(u.AdultFilter)
	t := header("🔞", T("فیلتر بزرگسالان ")+u.Username)
	t += T("الان: <b>") + adultLabel[m] + "</b>\n"
	t += T("ارث بری یعنی تنظیم گروه کاربر، و اگر گروه هم ارث بری باشد، تنظیم کلی پنل.\n\n")
	t += adultWGNote
	r.show(view{text: t, kb: Keyboard{adultPick(m, "uafs", id), nav(cbd("ue", id))}})
}

// adultShort is the user edit menu's button text.
func adultShort(v string) string {
	return T("🔞 بزرگسالان: ") + adultLabel[adultMode(v)]
}
