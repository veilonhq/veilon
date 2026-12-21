package tgbot

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPortCheckText(t *testing.T) {
	var busy pcResp
	_ = json.Unmarshal([]byte(`{"port":443,"tcp":true,"status":"busy","local":{"state":"inbound","other":"Main","server":"main"},"hints":["free_port"]}`), &busy)
	fa := localize(portCheckText(&busy), "fa")
	en := localize(portCheckText(&busy), "en")
	if !strings.Contains(fa, "پورت گرفته شده است") || !strings.Contains(fa, "«Main»") || !strings.Contains(en, "Port is in use") || !strings.Contains(en, "Inbound “Main” uses this port on Main server") {
		t.Fatalf("busy:\n%s\n%s", fa, en)
	}
	if strings.Contains(fa, "\u200c") {
		t.Fatal("ZWNJ in Persian text")
	}
	var blocked pcResp
	_ = json.Unmarshal([]byte(`{"port":8443,"udp":true,"status":"blocked","local":{"state":"free"},"external":{"udp":"closed","nodes":[{"name":"n1","udp":"closed"}]},"hints":["firewall","ufw"]}`), &blocked)
	en = localize(portCheckText(&blocked), "en")
	if !strings.Contains(en, "UDP: closed") || !strings.Contains(en, "sudo ufw allow 8443/udp") || !strings.Contains(en, "From node n1: UDP closed") {
		t.Fatalf("blocked:\n%s", en)
	}
	var dns pcResp
	_ = json.Unmarshal([]byte(`{"port":53,"tcp":true,"udp":true,"status":"open","local":{"state":"stub"},"dns":{"result":"open","arrived":2,"resolvers":[{"resolver":"8.8.8.8","ok":true},{"resolver":"1.1.1.1","ok":false,"note":"timeout"}]},"hints":["dns_stub_ok"]}`), &dns)
	en = localize(portCheckText(&dns), "en")
	if !strings.Contains(en, "UDP 53 is open from outside") || !strings.Contains(en, "8.8.8.8") || !strings.Contains(en, "sudo veilon dns-stub off") {
		t.Fatalf("dns:\n%s", en)
	}
}
