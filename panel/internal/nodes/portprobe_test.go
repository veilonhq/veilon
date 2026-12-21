package nodes

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/veilonhq/veilon/panel/internal/portcheck"
)

// The agent announces portprobe and its probe reaches a probe listener
// over TCP and UDP; bad requests are refused.
func TestAgentPortProbe(t *testing.T) {
	dir := t.TempDir()
	a := &Agent{Enrollment: &Enrollment{ID: 1}, Dir: dir, Core: &fakeCore{}}
	in := a.info()
	if !in.HasCap(CapPortProbe) {
		t.Fatal("portprobe capability missing")
	}
	h := a.Handler()
	post := func(body any) (int, PortProbeReply) {
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/portprobe", bytes.NewReader(b)))
		var out PortProbeReply
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	for _, bad := range []PortProbeRequest{{Host: "127.0.0.1", Port: 0, Proto: "tcp"}, {Host: "127.0.0.1", Port: 80, Proto: "icmp"},
		{Host: "", Port: 80, Proto: "tcp"}, {Host: "a/b", Port: 80, Proto: "tcp"}} {
		if code, _ := post(bad); code != 400 {
			t.Fatalf("%+v accepted: %d", bad, code)
		}
	}
	l, err := portcheck.Open(freeLocalPort(t), portcheck.Options{TCP: true, UDP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, proto := range []string{"tcp", "udp"} {
		code, r := post(PortProbeRequest{Host: "127.0.0.1", Port: l.Port, Proto: proto, Token: l.Token})
		if code != 200 || !r.Answered || !l.Reached(proto, false) {
			t.Fatalf("%s probe: %d %+v %v", proto, code, r, l.Hits())
		}
	}
	l.Close()
	code, r := post(PortProbeRequest{Host: "127.0.0.1", Port: l.Port, Proto: "tcp", Token: l.Token})
	if code != 200 || r.Connected || r.Answered || r.Error == "" {
		t.Fatalf("closed port: %d %+v", code, r)
	}
}

func freeLocalPort(t *testing.T) int {
	t.Helper()
	for i := 0; i < 20; i++ {
		ln, err := net.Listen("tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		p := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		if u, err := net.ListenPacket("udp", ":"+strconv.Itoa(p)); err == nil {
			u.Close()
			return p
		}
	}
	t.Fatal("no free port")
	return 0
}
