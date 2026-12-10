package tgbot_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/db"
)

// The adult content filter from the bot: the panel-wide switch, a group's
// and a user's inherit / on / off, in Persian and English.
func TestBotAdultFilter(t *testing.T) {
	r := newRig(t)
	now := time.Now().UTC()
	g := db.Group{Name: "kids", InboundIDs: "[]", Defaults: "{}", CreatedAt: now, UpdatedAt: now}
	r.gdb.Create(&g)
	u := db.User{Username: "alice", Status: db.StatusActive, ResetStrategy: db.ResetNone, UUID: "11111111-2222-4333-8444-555555555555", Password: "p", SubToken: "t", TrafficMultiplier: 1, GroupID: &g.ID}
	r.gdb.Create(&u)
	r.start()
	r.press("ps", "فیلتر محتوای بزرگسالان برای همه")
	c := r.press("afg", "برای همه کاربران (تنظیم کلی)")
	if !strings.Contains(fmt.Sprint(c.p["text"]), "kids") || !strings.Contains(fmt.Sprint(c.p["text"]), "دور زده می شود") {
		t.Fatalf("screen %v", c.p["text"])
	}
	r.press("aft", "فیلتر محتوای بزرگسالان")
	if !db.LoadSettings(r.gdb).AdultBlock {
		t.Fatal("global not switched on")
	}
	r.press(fmt.Sprintf("afp:%d:off", g.ID), "kids: خاموش")
	r.gdb.First(&g, g.ID)
	if g.AdultFilter != db.AdultOff {
		t.Fatalf("group %q", g.AdultFilter)
	}
	r.press(fmt.Sprintf("ue:%d", u.ID), "فیلتر بزرگسالان: ارث بری")
	r.press(fmt.Sprintf("uaf:%d", u.ID), "الان: <b>ارث بری")
	r.press(fmt.Sprintf("uafs:%d:on", u.ID), "فیلتر بزرگسالان: روشن")
	if r.user("alice").AdultFilter != db.AdultOn {
		t.Fatal("user not on")
	}
	// junk mode falls back to inherit
	r.press(fmt.Sprintf("uafs:%d:maybe", u.ID), "فیلتر بزرگسالان: ارث بری")
	if r.user("alice").AdultFilter != "" {
		t.Fatal("user not inherit")
	}
	// English
	_ = db.SetSetting(r.gdb, fmt.Sprintf("_telegram_lang_%d", adminID), "en")
	r.press("afg", "for every user (panel-wide)")
	r.press(fmt.Sprintf("uaf:%d", u.ID), "Now: <b>Inherit")
}
