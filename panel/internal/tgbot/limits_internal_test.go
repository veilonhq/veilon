package tgbot

import (
	"strings"
	"testing"
)

func TestLimitsBlock(t *testing.T) {
	if limitsBlock("vless", "", "") != "" {
		t.Error("vless has no limits")
	}
	b := limitsBlock("trusttunnel", "", "http2")
	if !strings.Contains(b, "محدودیت سرعت") || strings.Contains(b, "HTTP/3") || !strings.Contains(b, "IPv4") || !strings.Contains(b, "سرور اصلی") {
		t.Errorf("trusttunnel: %s", b)
	}
	if b := limitsBlock("slipstream", "", ""); !strings.Contains(b, "slipstream-client") || !strings.Contains(b, "root") {
		t.Errorf("slipstream: %s", b)
	}
	if b := limitsBlock("dnstt", "", ""); !strings.Contains(b, "SlipNet") || strings.Contains(b, "slipstream-client") {
		t.Errorf("dnstt: %s", b)
	}
	for _, id := range []string{"no_speed_limit", "h3_counted_late", "ipv4_only", "tcp_only", "no_share_link", "no_client_ip", "client_slipnet", "client_slipnet_slipstream", "slow", "needs_ns", "needs_root", "main_only"} {
		if limitText(id) == id {
			t.Errorf("no text for %s", id)
		}
	}
}
