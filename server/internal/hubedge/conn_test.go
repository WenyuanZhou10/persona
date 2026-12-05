package hubedge

import (
	"bytes"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proxyproto"
)

type singleConnListener struct {
	ch     chan net.Conn
	closed chan struct{}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *singleConnListener) Close() error {
	select {
	case <-l.closed:
	default:
		close(l.closed)
	}
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
}

// Regression test (#22224): a stalled Unix peer that never sends the edge's PROXY v2 header must not block
// RemoteAddr() or an outer proxyproto.Listener.Accept() indefinitely.
func TestRelayedHeaderDeadlineUnblocksAcceptRemoteAddr(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	rc := &relayed{Conn: server, headerTimeout: 50 * time.Millisecond}
	ln := &singleConnListener{ch: make(chan net.Conn, 1), closed: make(chan struct{})}
	defer ln.Close()
	ln.ch <- rc

	pl := &proxyproto.Listener{
		Listener: ln,
		Trusted:  []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		Timeout:  time.Second,
	}

	done := make(chan net.Addr, 1)
	go func() {
		c, err := pl.Accept()
		if err != nil {
			done <- nil
			return
		}
		done <- c.RemoteAddr()
	}()

	select {
	case addr := <-done:
		if addr == nil {
			t.Fatal("Accept returned nil addr / error")
		}
		// Timed-out relayed conn reports empty TCPAddr and closes the underlying connection.
		if ta, ok := addr.(*net.TCPAddr); !ok || len(ta.IP) != 0 {
			t.Fatalf("expected empty TCPAddr on header timeout, got %#v", addr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("proxyproto.Listener.Accept() hung waiting on relayed RemoteAddr()")
	}

	// Underlying conn was closed on timeout.
	buf := make([]byte, 1)
	if _, err := client.Read(buf); err == nil {
		t.Fatal("expected stalled peer conn to be closed after header timeout")
	}
}

// Verify that a valid PROXY v2 header succeeds, clears the internal header deadline afterward, and
// preserves any caller-supplied read deadline.
func TestRelayedHeaderClearsInternalDeadlineAndPreservesCallerDeadline(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	src := netip.MustParseAddrPort("203.0.113.10:54321")
	dst := netip.MustParseAddrPort("127.0.0.1:8080")
	hdr := proxyproto.AppendV2(nil, src, dst)

	rc := &relayed{Conn: server, headerTimeout: 80 * time.Millisecond}
	go func() {
		_, _ = client.Write(hdr)
	}()

	if got := rc.RemoteAddr().String(); got != src.String() {
		t.Fatalf("RemoteAddr = %q, want %q", got, src.String())
	}
	if got := rc.LocalAddr().String(); got != dst.String() {
		t.Fatalf("LocalAddr = %q, want %q", got, dst.String())
	}

	// Wait longer than headerTimeout using a timer channel, then send payload: the read must still succeed
	// because header() cleared its internal 80ms deadline.
	payload := []byte("hello-after-header")
	readDone := make(chan []byte, 1)
	readErr := make(chan error, 1)
	go func() {
		buf := make([]byte, len(payload))
		_, err := io.ReadFull(rc, buf)
		if err != nil {
			readErr <- err
			return
		}
		readDone <- buf
	}()

	timer := time.NewTimer(120 * time.Millisecond)
	defer timer.Stop()
	<-timer.C
	if _, err := client.Write(payload); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	select {
	case err := <-readErr:
		t.Fatalf("read after headerTimeout failed (internal deadline was not cleared): %v", err)
	case got := <-readDone:
		if !bytes.Equal(got, payload) {
			t.Fatalf("read %q, want %q", got, payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for payload read")
	}

	// Caller-set deadline set BEFORE header() runs must still take effect after header() completes.
	c2, s2 := net.Pipe()
	defer c2.Close()
	defer s2.Close()
	rc2 := &relayed{Conn: s2, headerTimeout: time.Second}
	if err := rc2.SetReadDeadline(time.Now().Add(60 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = c2.Write(hdr) }()
	if got := rc2.RemoteAddr().String(); got != src.String() {
		t.Fatalf("rc2 RemoteAddr = %q, want %q", got, src.String())
	}
	buf := make([]byte, 1)
	_, err := rc2.Read(buf)
	if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("expected caller read deadline timeout, got %v", err)
	}
}
