package comm

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func awaitState(t *testing.T, s *Session, want string) State {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		state := s.State()
		if state.Status == want {
			return state
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("state = %+v, want %q", s.State(), want)
	return State{}
}

func awaitEvent(t *testing.T, events <-chan Event, kind string) Event {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case e := <-events:
			if e.Kind == kind {
				return e
			}
			if e.Kind == "ERR" {
				t.Fatalf("communication error: %s", e.Message)
			}
		case <-timer.C:
			t.Fatalf("event %s timed out", kind)
		}
	}
}

func TestTCPFramesAndTarget(t *testing.T) {
	events := make(chan Event, 64)
	s := OpenNetwork(t.Context(), NetworkConfig{Mode: "TCP Server", Family: "IPv4", Local: "127.0.0.1:0", Filter: "白名单", Addresses: "127.0.0.0/8"},
		Framing{Max: 32, Idle: time.Second, End: []byte("\r\n")}, func(e Event) { events <- e }, nil)
	t.Cleanup(func() { s.Stop(); <-s.Done() })
	local := awaitState(t, s, "监听中").Local
	dial := func() net.Conn {
		conn, err := net.Dial("tcp", local)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	a, b := dial(), dial()
	for _, part := range []string{"A\r", "\nB\r\n"} {
		if _, err := a.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"A\r\n", "B\r\n"} {
		e := awaitEvent(t, events, "RX")
		if string(e.Data) != text {
			t.Fatalf("frame %q", e.Data)
		}
	}
	target, err := s.Resolve(a.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Send(t.Context(), target[0], []byte{1, 2, 3}, "test"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	_ = a.SetReadDeadline(time.Now().Add(time.Second))
	if _, err = io.ReadFull(a, buf); err != nil || !bytes.Equal(buf, []byte{1, 2, 3}) {
		t.Fatalf("read %v %v", buf, err)
	}
	_ = b.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, err = b.Read(buf); err == nil {
		t.Fatal("unselected peer received bytes")
	}
	s.Disconnect(target[0])
	deadline := time.Now().Add(time.Second)
	for len(s.State().Peers) > 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if err = s.Send(t.Context(), target[0], []byte("stale"), "test"); err == nil {
		t.Fatal("stale send succeeded")
	}
}

func TestUDPDatagramBoundaries(t *testing.T) {
	for _, tc := range []struct{ family, addr string }{{"IPv4", "127.0.0.1:0"}, {"IPv6", "[::1]:0"}} {
		t.Run(tc.family, func(t *testing.T) {
			listener, err := net.ListenPacket("udp", tc.addr)
			if err != nil && tc.family == "IPv6" {
				t.Skip(err)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			events := make(chan Event, 64)
			s := OpenNetwork(t.Context(), NetworkConfig{Mode: "UDP", Family: tc.family, Local: tc.addr}, Framing{Max: 1}, func(e Event) { events <- e }, nil)
			defer func() { s.Stop(); <-s.Done() }()
			local := awaitState(t, s, "已打开").Local
			addr, err := net.ResolveUDPAddr("udp", local)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = listener.WriteTo([]byte{0xff, 0x00, 0x01}, addr); err != nil {
				t.Fatal(err)
			}
			e := awaitEvent(t, events, "RX")
			if !bytes.Equal(e.Data, []byte{0xff, 0x00, 0x01}) {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err = s.Send(ctx, e.Target, e.Data, "reply"); err != nil {
				t.Fatal(err)
			}
			_ = listener.SetReadDeadline(time.Now().Add(time.Second))
			buf := make([]byte, 8)
			n, _, err := listener.ReadFrom(buf)
			if err != nil || !bytes.Equal(buf[:n], e.Data) {
				t.Fatalf("reply %v %v", buf[:n], err)
			}
		})
	}
}

func TestTCPClientReconnect(t *testing.T) {
	first, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	host := first.Addr().String()
	s := OpenNetwork(t.Context(), NetworkConfig{Mode: "TCP Client", Family: "IPv4", Remote: host, Reconnect: true}, Framing{}, nil, nil)
	defer func() { s.Stop(); <-s.Done() }()
	state := awaitState(t, s, "已连接")
	peer, err := first.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	_ = peer.Close()
	awaitState(t, s, "等待重连")
	next, err := net.Listen("tcp4", host)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	reconnected := awaitState(t, s, "已连接")
	if len(reconnected.Peers) != 1 || reconnected.Peers[0].ID == state.Peers[0].ID {
		t.Fatalf("connection identity was reused: %+v, %+v", state, reconnected)
	}
	if err = s.Send(t.Context(), state.Peers[0], []byte{1}, "stale"); err == nil {
		t.Fatal("stale target was accepted")
	}
}

func TestTCPBindFailureAndDeny(t *testing.T) {
	events := make(chan Event, 32)
	bound, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bound.Close()
	s := OpenNetwork(t.Context(), NetworkConfig{Mode: "TCP Server", Family: "IPv4", Local: bound.Addr().String()}, Framing{}, func(event Event) { events <- event }, nil)
	defer s.Stop()
	select {
	case <-s.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("occupied port did not fail")
	}
	if event := awaitEvent(t, events, "ERR"); event.Message == "" {
		t.Fatal("the bind error was lost")
	}
	denied := OpenNetwork(t.Context(), NetworkConfig{Mode: "TCP Server", Family: "IPv4", Local: "127.0.0.1:0", Filter: "白名单", Addresses: "192.0.2.1"},
		Framing{}, func(event Event) { events <- event }, nil)
	defer func() { denied.Stop(); <-denied.Done() }()
	conn, err := net.Dial("tcp4", awaitState(t, denied, "监听中").Local)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if event := awaitEvent(t, events, "INFO"); event.Message != "已拒绝客户端" {
		t.Fatalf("expected rejection, got %+v", event)
	}
	if len(denied.State().Peers) != 0 {
		t.Fatal("denied peer entered client list")
	}
}
