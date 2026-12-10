package tunnel

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSH tunnel, built into Veilon (no download): the exit runs an SSH server
// on the tunnel port that accepts only the entry's key and only opens
// "direct-tcpip" channels to the tunnel's own targets; the entry keeps one
// SSH connection to it (the exit's host key pinned) and opens a channel per
// client connection on its forwards. Plain SSH on the wire (like ssh -L).
// TCP only. A real-IP forward starts its channel with a PROXY v2 header.

// NewSSHKey returns an ed25519 key: the base64 seed and the public key in
// authorized_keys form.
func NewSSHKey() (seed, pub string) {
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	sp, _ := ssh.NewPublicKey(k.Public())
	return base64.StdEncoding.EncodeToString(k.Seed()), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
}

func sshSigner(seed string) (ssh.Signer, error) {
	b, err := base64.StdEncoding.DecodeString(seed)
	if err != nil || len(b) != ed25519.SeedSize {
		return nil, fmt.Errorf("bad ssh key")
	}
	return ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(b))
}

func sshPub(s string) (ssh.PublicKey, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s))
	return k, err
}

const sshUser = "veilon-tunnel"

func renderSSH(s Side, o Options) (func(ctx context.Context, logf func(string), ready func()) error, error) {
	if o.SSHHostKey == "" || o.SSHHostPub == "" || o.SSHClientKey == "" || o.SSHClientPub == "" {
		return nil, fmt.Errorf("tunnel %d: ssh keys missing", s.ID)
	}
	if s.Role == RoleExit {
		host, err := sshSigner(o.SSHHostKey)
		if err != nil {
			return nil, fmt.Errorf("tunnel %d: %v", s.ID, err)
		}
		client, err := sshPub(o.SSHClientPub)
		if err != nil {
			return nil, fmt.Errorf("tunnel %d: bad client key", s.ID)
		}
		allow := map[string]bool{}
		for _, a := range allowedTargets(s, "tcp") {
			if a.Proto == "tcp" {
				allow[hostPort(a.Host, a.Port)] = true
			}
		}
		addr := hostPort("0.0.0.0", s.ControlPort)
		return func(ctx context.Context, logf func(string), ready func()) error {
			return sshServe(ctx, addr, host, client, allow, logf, ready)
		}, nil
	}
	signer, err := sshSigner(o.SSHClientKey)
	if err != nil {
		return nil, fmt.Errorf("tunnel %d: %v", s.ID, err)
	}
	hostKey, err := sshPub(o.SSHHostPub)
	if err != nil {
		return nil, fmt.Errorf("tunnel %d: bad host key", s.ID)
	}
	type lst struct {
		listen string
		target string
		realIP bool
	}
	ls := []lst{{hostPort("127.0.0.1", s.ProbePort), hostPort(echoHost, s.ProbePort), false}}
	for _, f := range s.Forwards {
		if f.Proto == "tcp" {
			ls = append(ls, lst{hostPort("0.0.0.0", f.Listen), hostPort(fwdHost(f), f.TargetPort), f.RealIP})
		}
	}
	peer := hostPort(s.Peer, s.ControlPort)
	return func(ctx context.Context, logf func(string), ready func()) error {
		cl := &sshClient{peer: peer, cfg: &ssh.ClientConfig{User: sshUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
			HostKeyCallback: ssh.FixedHostKey(hostKey), Timeout: 10 * time.Second}, logf: logf}
		var lns []net.Listener
		defer func() {
			for _, l := range lns {
				l.Close()
			}
			cl.close()
		}()
		for _, x := range ls {
			l, err := net.Listen("tcp", x.listen)
			if err != nil {
				return err
			}
			lns = append(lns, l)
			go func(l net.Listener, target string, realIP bool) {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					go cl.forward(ctx, c, target, realIP)
				}
			}(l, x.target, x.realIP)
		}
		// Keep the connection up: dial at once, then check it every 15 s.
		fails := 0
		for {
			if err := cl.ensure(); err != nil {
				fails++
				logf("[veilon] ssh: " + err.Error())
				if fails >= 3 {
					return err // the runner restarts with a pause
				}
			} else {
				fails = 0
				ready()
				if _, _, err := cl.request("keepalive@openssh.com"); err != nil {
					logf("[veilon] ssh keepalive: " + err.Error())
					cl.close()
				}
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(15 * time.Second):
			}
		}
	}, nil
}

type sshClient struct {
	peer string
	cfg  *ssh.ClientConfig
	logf func(string)
	mu   sync.Mutex
	c    *ssh.Client
}

func (s *sshClient) ensure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.c != nil {
		return nil
	}
	c, err := ssh.Dial("tcp", s.peer, s.cfg)
	if err != nil {
		return err
	}
	s.c = c
	go func() {
		_ = c.Wait()
		s.mu.Lock()
		if s.c == c {
			s.c = nil
		}
		s.mu.Unlock()
	}()
	return nil
}

func (s *sshClient) get() *ssh.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c
}

func (s *sshClient) close() {
	s.mu.Lock()
	c := s.c
	s.c = nil
	s.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

func (s *sshClient) request(name string) (bool, []byte, error) {
	c := s.get()
	if c == nil {
		return false, nil, errors.New("not connected")
	}
	type res struct {
		ok  bool
		b   []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		ok, b, err := c.SendRequest(name, true, nil)
		ch <- res{ok, b, err}
	}()
	select {
	case r := <-ch:
		return r.ok, r.b, r.err
	case <-time.After(10 * time.Second):
		return false, nil, errors.New("timeout")
	}
}

func (s *sshClient) forward(ctx context.Context, c net.Conn, target string, realIP bool) {
	defer c.Close()
	if s.get() == nil {
		if err := s.ensure(); err != nil {
			return
		}
	}
	cl := s.get()
	if cl == nil {
		return
	}
	src, _ := c.RemoteAddr().(*net.TCPAddr)
	ch, err := cl.Dial("tcp", target)
	if err != nil {
		s.logf("[veilon] ssh channel to " + target + ": " + err.Error())
		return
	}
	defer ch.Close()
	if realIP && src != nil {
		dst, _ := c.LocalAddr().(*net.TCPAddr)
		if dst == nil {
			dst = &net.TCPAddr{IP: net.IPv4zero}
		}
		if _, err := ch.Write(ProxyHeaderV2(src, dst)); err != nil {
			return
		}
	}
	pipe(ctx, c, ch)
}

// pipe copies both ways until either side ends.
func pipe(ctx context.Context, a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	select {
	case <-done:
		// let the other half finish its last bytes
		select {
		case <-done:
		case <-time.After(30 * time.Second):
		case <-ctx.Done():
		}
	case <-ctx.Done():
	}
}

func sshServe(ctx context.Context, addr string, host ssh.Signer, client ssh.PublicKey, allow map[string]bool, logf func(string), ready func()) error {
	want := client.Marshal()
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if m.User() == sshUser && string(k.Marshal()) == string(want) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("denied")
		},
		ServerVersion: "SSH-2.0-OpenSSH_9.6",
		MaxAuthTries:  2,
	}
	cfg.AddHostKey(host)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	ready()
	go func() { <-ctx.Done(); l.Close() }()
	var conns sync.WaitGroup
	defer conns.Wait()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		conns.Add(1)
		go func() {
			defer conns.Done()
			sshConn(ctx, c, cfg, allow, logf)
		}()
	}
}

func sshConn(ctx context.Context, c net.Conn, cfg *ssh.ServerConfig, allow map[string]bool, logf func(string)) {
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	defer sc.Close()
	go func() {
		<-ctx.Done()
		sc.Close()
	}()
	go func() {
		for r := range reqs {
			if r.WantReply {
				_ = r.Reply(r.Type == "keepalive@openssh.com", nil)
			}
		}
	}()
	for nc := range chans {
		if nc.ChannelType() != "direct-tcpip" {
			_ = nc.Reject(ssh.UnknownChannelType, "not allowed")
			continue
		}
		var d struct {
			Host  string
			Port  uint32
			OHost string
			OPort uint32
		}
		if err := ssh.Unmarshal(nc.ExtraData(), &d); err != nil {
			_ = nc.Reject(ssh.ConnectionFailed, "bad request")
			continue
		}
		to := hostPort(d.Host, int(d.Port))
		if !allow[to] {
			_ = nc.Reject(ssh.Prohibited, "not a target of this tunnel")
			continue
		}
		go func(nc ssh.NewChannel, to string) {
			t, err := net.DialTimeout("tcp", to, 10*time.Second)
			if err != nil {
				_ = nc.Reject(ssh.ConnectionFailed, err.Error())
				return
			}
			ch, rq, err := nc.Accept()
			if err != nil {
				t.Close()
				return
			}
			go ssh.DiscardRequests(rq)
			defer t.Close()
			defer ch.Close()
			pipeCh(ctx, t, ch)
		}(nc, to)
	}
}

// pipeCh is pipe with an SSH channel on one side.
func pipeCh(ctx context.Context, a net.Conn, ch ssh.Channel) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(a, ch)
		if cw, ok := a.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(ch, a)
		_ = ch.CloseWrite()
		done <- struct{}{}
	}()
	select {
	case <-done:
		select {
		case <-done:
		case <-time.After(30 * time.Second):
		case <-ctx.Done():
		}
	case <-ctx.Done():
	}
}
