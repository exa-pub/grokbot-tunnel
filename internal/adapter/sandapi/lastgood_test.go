package sandapi

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// conn is a connection to remote.
type conn struct {
	net.Conn
	remote net.Addr
}

func (c conn) RemoteAddr() net.Addr { return c.remote }

// fakeDial answers dials from a table: an address dials, or fails with its
// error.
type fakeDial struct {
	errs  map[string]error
	dials []string
}

func (f *fakeDial) dial(_ context.Context, _, address string) (net.Conn, error) {
	f.dials = append(f.dials, address)
	if err := f.errs[address]; err != nil {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err}
	}
	host, port, _ := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	if ip == nil {
		ip = net.ParseIP("192.0.2.7")
	}
	p, _ := strconv.Atoi(port)
	return conn{remote: &net.TCPAddr{IP: ip, Port: p}}, nil
}

// A name that cannot be resolved for the time being, or not at all, is
// dialed at the address that last answered for it.
func TestLastGoodAddress(t *testing.T) {
	for _, dnsErr := range []*net.DNSError{
		{Err: "no such host", Name: "api.test", IsNotFound: true},
		{Err: "server misbehaving", Name: "api.test", IsTemporary: true},
		{Err: "i/o timeout", Name: "api.test", IsTimeout: true},
	} {
		f := &fakeDial{errs: map[string]error{}}
		l := &lastGood{dial: f.dial}
		c, err := l.DialContext(t.Context(), "tcp", "api.test:443")
		require.NoError(t, err)
		require.NotNil(t, c)

		f.errs["api.test:443"] = dnsErr
		c, err = l.DialContext(t.Context(), "tcp", "api.test:443")
		require.NoError(t, err, dnsErr.Err)
		assert.Equal(t, "192.0.2.7:443", c.RemoteAddr().String())
		assert.Equal(t, []string{"api.test:443", "api.test:443", "192.0.2.7:443"}, f.dials)
	}
}

// Other errors, names never resolved, other hosts and addresses are not
// helped: the error stays.
func TestLastGoodAddressOnly(t *testing.T) {
	notFound := &net.DNSError{Err: "no such host", Name: "api.test", IsNotFound: true}
	f := &fakeDial{errs: map[string]error{"api.test:443": notFound}}
	l := &lastGood{dial: f.dial}
	_, err := l.DialContext(t.Context(), "tcp", "api.test:443")
	require.ErrorAs(t, err, new(*net.DNSError), "never resolved")

	delete(f.errs, "api.test:443")
	_, err = l.DialContext(t.Context(), "tcp", "api.test:443")
	require.NoError(t, err)
	f.errs["api.test:443"] = syscall.ECONNREFUSED
	_, err = l.DialContext(t.Context(), "tcp", "api.test:443")
	require.ErrorIs(t, err, syscall.ECONNREFUSED, "not a lookup error")
	f.errs["other.test:443"] = notFound
	_, err = l.DialContext(t.Context(), "tcp", "other.test:443")
	require.ErrorAs(t, err, new(*net.DNSError), "another host")

	// When the last good address fails as well, both errors are told.
	f.errs["api.test:443"] = notFound
	f.errs["192.0.2.7:443"] = syscall.EHOSTUNREACH
	_, err = l.DialContext(t.Context(), "tcp", "api.test:443")
	require.ErrorIs(t, err, syscall.EHOSTUNREACH)
	require.ErrorAs(t, err, new(*net.DNSError))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.errs["192.0.2.7:443"] = nil
	_, err = l.DialContext(ctx, "tcp", "api.test:443")
	require.Error(t, err, "canceled")
	assert.NotErrorIs(t, err, syscall.EHOSTUNREACH)
}

// The transport dials through it, with the dial of the transport it copies.
func TestLastGoodAddressTransport(t *testing.T) {
	base := &http.Transport{}
	tr := LastGoodAddress(base)
	assert.NotNil(t, tr.DialContext)
	assert.Nil(t, base.DialContext, "base is not changed")
}
