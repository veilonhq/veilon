package tunnel

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// The health probe: the entry sends 16 random bytes through the tunnel,
// the exit answers HMAC-SHA256(secret, nonce). A right answer proves the
// path reaches this tunnel's exit, not just a local listener.

const nonceLen = 16

func answer(secret string, nonce []byte) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(nonce)
	return m.Sum(nil)
}

// Echo answers the probe on the exit side (tcp and/or udp).
type Echo struct {
	Secret string
	ln     net.Listener
	pc     net.PacketConn
	wg     sync.WaitGroup
}

// StartEcho listens on addr with l4 "tcp" or "udp".
func StartEcho(addr, l4, secret string) (*Echo, error) {
	e := &Echo{Secret: secret}
	if l4 == "udp" {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return nil, err
		}
		e.pc = pc
		e.wg.Add(1)
		go e.serveUDP()
		return e, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	e.ln = ln
	e.wg.Add(1)
	go e.serveTCP()
	return e, nil
}

func (e *Echo) serveTCP() {
	defer e.wg.Done()
	for {
		c, err := e.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			// A tunnel that adds the client's address to every stream
			// (Backhaul proxy_protocol) puts a PROXY header first.
			br := bufio.NewReader(c)
			if _, err := ReadProxyHeader(br); err != nil {
				return
			}
			for {
				n := make([]byte, nonceLen)
				if _, err := io.ReadFull(br, n); err != nil {
					return
				}
				if _, err := c.Write(answer(e.Secret, n)); err != nil {
					return
				}
			}
		}()
	}
}

func (e *Echo) serveUDP() {
	defer e.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, from, err := e.pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if n != nonceLen {
			continue
		}
		_, _ = e.pc.WriteTo(answer(e.Secret, buf[:n]), from)
	}
}

// Close stops the echo.
func (e *Echo) Close() {
	if e.ln != nil {
		e.ln.Close()
	}
	if e.pc != nil {
		e.pc.Close()
	}
	e.wg.Wait()
}

// ErrBadAnswer: something answered the probe, but not this tunnel's exit.
var ErrBadAnswer = errors.New("wrong probe answer (not this tunnel's exit)")

// Probe measures one round trip through the tunnel.
func Probe(ctx context.Context, addr, l4, secret string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, l4, addr)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	dl, _ := ctx.Deadline()
	_ = c.SetDeadline(dl)
	n := make([]byte, nonceLen)
	_, _ = rand.Read(n)
	want := answer(secret, n)
	got := make([]byte, len(want))
	t0 := time.Now()
	if l4 == "udp" {
		// Datagrams may get lost while a tunnel comes up: a few tries.
		for i := 0; ; i++ {
			if _, err := c.Write(n); err != nil {
				return 0, err
			}
			_ = c.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
			k, err := c.Read(got)
			if err == nil && k == len(want) {
				break
			}
			if i >= 2 || ctx.Err() != nil {
				if err == nil {
					err = ErrBadAnswer
				}
				return 0, err
			}
			t0 = time.Now()
		}
	} else {
		if _, err := c.Write(n); err != nil {
			return 0, err
		}
		if _, err := io.ReadFull(c, got); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return 0, errors.New("the tunnel closed the probe (the other side is not connected)")
			}
			return 0, err
		}
	}
	rtt := time.Since(t0)
	if !hmac.Equal(got, want) {
		return 0, ErrBadAnswer
	}
	return rtt, nil
}
