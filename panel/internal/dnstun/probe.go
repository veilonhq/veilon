package dnstun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// The port check's end-to-end DNS test: the server answers a random name
// under the tunnel domain for a few seconds (see cores.DNSHub.StartProbe)
// and public resolvers are asked for it. A resolver that returns the token
// proves that the delegation works and that port 53 of the server is
// reachable from the internet over UDP.

// ProbeTXTPrefix starts the TXT answer the server gives for a probe name.
const ProbeTXTPrefix = "veilon-probe="

// ProbeName returns a fresh random probe name under domain and its token.
func ProbeName(domain string) (name, token string) {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	token = hex.EncodeToString(b)
	return "vp" + token + "." + strings.TrimSuffix(strings.ToLower(domain), "."), token
}

// ResolverAnswer is what one public resolver returned for the probe name.
type ResolverAnswer struct {
	Resolver string `json:"resolver"`
	// OK: the resolver returned the token.
	OK bool `json:"ok"`
	// Note: "" (ok), "no_answer" (answered without the token: NXDOMAIN or
	// an empty answer), "servfail" (the resolver got no answer from the
	// name server), "timeout" or "error".
	Note   string `json:"note,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// ProbeResolvers asks each public resolver (in parallel) for the TXT record
// of name and reports which returned the token.
func ProbeResolvers(ctx context.Context, name, token string) []ResolverAnswer {
	out := make([]ResolverAnswer, len(Resolvers))
	var wg sync.WaitGroup
	for i, r := range Resolvers {
		wg.Add(1)
		go func(i int, r string) {
			defer wg.Done()
			a := ResolverAnswer{Resolver: strings.TrimSuffix(r, ":53")}
			ans, _, err := queryWith(ctx, ProbeExchanger, r, name, dnsmessage.TypeTXT, true)
			switch {
			case err != nil && isTimeout(err):
				a.Note = "timeout"
			case err != nil && strings.Contains(err.Error(), "ServerFailure"):
				// The resolver could not reach (or got no answer from) the
				// tunnel domain's name server.
				a.Note = "servfail"
			case err != nil:
				a.Note, a.Detail = "error", err.Error()
			default:
				for _, v := range ans {
					if v == ProbeTXTPrefix+token {
						a.OK = true
					}
				}
				if !a.OK {
					a.Note = "no_answer"
				}
			}
			out[i] = a
		}(i, r)
	}
	wg.Wait()
	return out
}

func isTimeout(err error) bool {
	type timeout interface{ Timeout() bool }
	if t, ok := err.(timeout); ok && t.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline exceeded")
}

// ProbeExchanger sends the probe query; resolvers wait several seconds for
// a name server that does not answer before they give up, so it waits
// longer than the records check (tests replace it).
var ProbeExchanger = func(ctx context.Context, server string, q []byte) ([]byte, error) {
	return exchangeT(ctx, server, q, 10*time.Second)
}

// Holders lists the sockets bound to port (TCP: listening only) and the
// processes holding them when /proc lets this process see them.
func Holders(port int) []Holder {
	h := holders(port)
	if h == nil {
		return []Holder{}
	}
	return h
}
