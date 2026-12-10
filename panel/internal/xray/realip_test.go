package xray

import (
	"encoding/json"
	"testing"

	"github.com/veilonhq/veilon/panel/internal/db"
	"github.com/veilonhq/veilon/panel/internal/inbounds"
)

// An inbound served through a real-IP tunnel reads the PROXY header and
// listens on loopback only; the others stay as they were.
func TestRealIPInbound(t *testing.T) {
	dir := t.TempDir()
	ibs := []inbounds.View{
		{ID: 1, Remark: "a", Protocol: "vless", Port: 443, Network: "ws", Security: "none", Listen: "0.0.0.0"},
		{ID: 2, Remark: "b", Protocol: "vless", Port: 444, Network: "tcp", Security: "none"},
		{ID: 3, Remark: "c", Protocol: "socks", Port: 1080, Settings: inbounds.Settings{NoAuth: true}},
	}
	users := map[int64][]db.User{1: {{ID: 7, Username: "alice", UUID: "uuid-7"}}, 2: {{ID: 7, Username: "alice", UUID: "uuid-7"}}}
	b, err := Build(&Input{Inbounds: ibs, Users: users, APIPort: 10085, DataDir: dir, AssetDir: dir, RealIP: map[int64]bool{1: true, 3: true}})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Inbounds []struct {
			Tag    string `json:"tag"`
			Listen string `json:"listen"`
			Stream struct {
				Network string `json:"network"`
				Sockopt struct {
					PP bool `json:"acceptProxyProtocol"`
				} `json:"sockopt"`
			} `json:"streamSettings"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]any{}
	for _, ib := range cfg.Inbounds {
		got[ib.Tag] = [2]any{ib.Listen, ib.Stream.Sockopt.PP}
		if ib.Tag == "inbound-1" && ib.Stream.Network != "ws" {
			t.Fatalf("stream settings lost: %s", b)
		}
	}
	if got["inbound-1"] != [2]any{"127.0.0.1", true} || got["inbound-3"] != [2]any{"127.0.0.1", true} || got["inbound-2"] != [2]any{"0.0.0.0", false} {
		t.Fatalf("%v\n%s", got, b)
	}
}
