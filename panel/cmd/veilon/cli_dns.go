package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/veilonhq/veilon/panel/internal/dnstun"
)

// cmdDNSStub switches systemd-resolved's stub listener (127.0.0.53:53) off
// and back for DNS tunnel inbounds: "veilon dns-stub off|on|status". The
// panel runs as its own user with a read-only /etc, so this root command
// does what its "switch off" button cannot; the panel shows the command.
func cmdDNSStub(args []string) error {
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "status":
		st := dnstun.Probe(53, false)
		if st.State == "busy" && len(st.Holders) > 0 {
			ours := true
			for _, h := range st.Holders {
				ours = ours && h.Process == "veilon"
			}
			if ours {
				st.State = "veilon (the panel's DNS router)"
			}
		}
		fmt.Printf("systemd-resolved running: %v\nstub listener switched off by Veilon: %v\nport 53: %s\n", st.Resolved, st.StubOff, st.State)
		for _, h := range st.Holders {
			fmt.Printf("  %s %s %s\n", h.Proto, h.Address, h.Process)
		}
		return nil
	case "off", "disable", "on", "restore", "enable":
	default:
		return errors.New("usage: veilon dns-stub off|on|status")
	}
	if err := requireRoot(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if action == "off" || action == "disable" {
		if err := dnstun.DisableStub(ctx); err != nil {
			if errors.Is(err, dnstun.ErrNoResolved) {
				okf("systemd-resolved does not run: nothing to switch off")
				return nil
			}
			return err
		}
		okf("systemd-resolved's stub listener is off; /etc/resolv.conf lists the real resolvers and names still resolve (undo: veilon dns-stub on)")
		return nil
	}
	if err := dnstun.RestoreStub(ctx); err != nil {
		return err
	}
	okf("systemd-resolved's stub listener is back on 127.0.0.53 and names resolve")
	return nil
}
