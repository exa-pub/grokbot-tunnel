package sandapi

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

// LastGoodAddress returns a copy of base that keeps, for every host it
// connected to, the address it last connected to, and dials that address
// when the host's name can then not be resolved because it is not found or
// the resolver fails for the time being. Since 1.11 the desktop's
// user-computer channel resolves so (its kdt: the last answer kept, given
// on ENOTFOUND and EAI_AGAIN); its other clients do not.
//
// The desktop keeps all the addresses of the last lookup; this keeps the
// one that answered, so that Go still resolves and races the address
// families itself.
func LastGoodAddress(base *http.Transport) *http.Transport {
	t := base.Clone()
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	t.DialContext = (&lastGood{dial: dial}).DialContext
	return t
}

type lastGood struct {
	dial func(ctx context.Context, network, address string) (net.Conn, error)

	mu   sync.Mutex
	good map[string]net.IP // by host name
}

// DialContext dials address and, if resolving its host fails, the address
// that last answered for the host.
func (l *lastGood) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := l.dial(ctx, network, address)
	host, port, splitErr := net.SplitHostPort(address)
	if splitErr != nil || net.ParseIP(host) != nil {
		return conn, err
	}
	if err == nil {
		if addr, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
			l.keep(host, addr.IP)
		}
		return conn, nil
	}
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound && !dnsErr.IsTemporary && !dnsErr.IsTimeout {
		return nil, err
	}
	ip := l.last(host)
	if ip == nil || ctx.Err() != nil {
		return nil, err
	}
	log.Printf("resolve %s: %v; dialing its last good address %s", host, dnsErr, ip)
	conn, fallbackErr := l.dial(ctx, network, net.JoinHostPort(ip.String(), port))
	if fallbackErr != nil {
		return nil, errors.Join(err, fallbackErr)
	}
	return conn, nil
}

func (l *lastGood) keep(host string, ip net.IP) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.good == nil {
		l.good = map[string]net.IP{}
	}
	l.good[host] = ip
}

func (l *lastGood) last(host string) net.IP {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.good[host]
}
