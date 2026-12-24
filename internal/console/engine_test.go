package console

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"scomm_viva/internal/comm"
)

func connection(t *testing.T, e *Engine, c comm.Channel, want string) comm.State {
	t.Helper()
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		if state := e.Session(c).State(); state.Status == want {
			return state
		}
		time.Sleep(time.Millisecond)
	}
	entries, _, _ := e.Since(0)
	t.Fatalf("expected %s %s, got %+v (events %+v)", c, want, e.Session(c).State(), entries)
	return comm.State{}
}

func newServer(t *testing.T, e *Engine) string {
	t.Helper()
	e.OpenNetwork(comm.NetworkConfig{Mode: "TCP Server", Local: "127.0.0.1:0", Family: "IPv4"},
		comm.Framing{Max: 4096, Idle: 20 * time.Millisecond, End: []byte("\n")})
	return connection(t, e, comm.Network, "监听中").Local
}

func tcp(t *testing.T, address string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func target(t *testing.T, e *Engine, channel comm.Channel, key string) Destination {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d, err := e.Destination(channel, key)
		if err == nil {
			return d
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("no target %s %s", channel, key)
	return Destination{}
}

func replyRule(name, match, reply string) Rule {
	return Rule{Command: Command{Name: name, Enabled: true, Payload: Payload{Format: "文本", Encoding: "UTF-8", Data: reply, Suffix: "无", Checksum: "无"}},
		MatchMode: "正则", Match: match}
}

func TestAutoReplyAndStop(t *testing.T) {
	e := NewEngine(nil)
	defer e.Close()
	addr := newServer(t, e)
	a, b := tcp(t, addr), tcp(t, addr)
	if err := e.SetRules([]Rule{replyRule("one", "^ping", "one"), replyRule("two", "ping", "two")}); err != nil {
		t.Fatal(err)
	}
	_, _ = a.Write([]byte("ping\n"))
	_ = a.SetReadDeadline(time.Now().Add(time.Second))
	got := make([]byte, 3)
	if _, err := io.ReadFull(a, got); err != nil || string(got) != "one" {
		t.Fatalf("%q %v", got, err)
	}
	_ = b.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if n, err := b.Read(got); n != 0 || err == nil {
		t.Fatal("reply misrouted")
	}
	d := target(t, e, comm.Network, a.LocalAddr().String())
	if err := e.Sequence(d, []SendTask{{Bytes: []byte("x"), Delay: time.Second}}, 0, time.Second, "test"); err != nil {
		t.Fatal(err)
	}
	e.Cancel(comm.Network)
	_ = a.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if n, err := a.Read(got); n != 0 || err == nil {
		t.Fatal("cancelled send wrote bytes")
	}
}

func TestDisableAutoReplyCancelsPendingResponse(t *testing.T) {
	e := NewEngine(nil)
	defer e.Close()
	conn := tcp(t, newServer(t, e))
	rule := replyRule("delayed", "^ping", "pong")
	rule.DelayMS = 300
	if err := e.SetRules([]Rule{rule}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("ping\n")); err != nil {
		t.Fatal(err)
	}
	started := false
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		started = e.automationBusy[1] > 0
		e.mu.Unlock()
		if started {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !started {
		t.Fatal("reply job did not begin")
	}
	if err := e.SetRules(nil); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
	buf := make([]byte, 4)
	if n, err := conn.Read(buf); n != 0 || err == nil {
		t.Fatalf("disabled reply still wrote %q", buf[:n])
	}
}

func TestBinaryFile100MiB(t *testing.T) {
	if testing.Short() {
		t.Skip("file integration")
	}
	e := NewEngine(nil)
	defer e.Close()
	c := tcp(t, newServer(t, e))
	d := target(t, e, comm.Network, c.LocalAddr().String())
	file, err := os.Create(filepath.Join(t.TempDir(), "100MiB.bin"))
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	output := io.MultiWriter(file, hash)
	block := make([]byte, 1<<20)
	for i := range block {
		block[i] = byte(i*13 + 31)
	}
	for range 100 {
		if _, err := output.Write(block); err != nil {
			t.Fatal(err)
		}
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if err = e.File(d, file.Name(), 32768, 0); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	sink := sha256.New()
	if n, err := io.CopyN(sink, c, 100<<20); err != nil || n != 100<<20 {
		t.Fatalf("%d %v", n, err)
	}
	if !bytes.Equal(hash.Sum(nil), sink.Sum(nil)) {
		t.Fatal("100 MiB checksum mismatch")
	}
	t.Logf("100 MiB SHA-256 %x", sink.Sum(nil))
}

func TestSerialPTYBridge(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix PTY fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	cmd := exec.CommandContext(t.Context(), python, "-u", "-c", `
import os, pty, sys, termios, tty, threading
m, s = pty.openpty()
tty.setraw(s)
print(os.ttyname(s), flush=True)
def pump():
    while True:
        b = os.read(0, 32768)
        if not b:
            return
        while b:
            b = b[os.write(m, b):]
threading.Thread(target=pump,daemon=True).start()
while True:
    b = os.read(m,32768)
    while b:
        b = b[os.write(1,b):]
`)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	reader := bufio.NewReader(output)
	name, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(nil)
	defer e.Close()
	config := Defaults().Serial
	config.Path = strings.TrimSpace(name)
	e.OpenSerial(config, comm.Framing{Max: 1024, Idle: 20 * time.Millisecond})
	connection(t, e, comm.Serial, "已打开")
	a := tcp(t, newServer(t, e))
	serial := target(t, e, comm.Serial, "")
	network := target(t, e, comm.Network, a.LocalAddr().String())
	file := filepath.Join(t.TempDir(), "capture.bin")
	if err = e.Capture(comm.Serial, file); err != nil {
		t.Fatal(err)
	}
	if err = e.SetBridge(&Bridge{Serial: serial, Network: network, Up: true, Down: true}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	payload := []byte{0, 0xff, 0x13, 0x11}
	if _, err = input.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = a.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err = io.ReadFull(a, buf); err != nil || !bytes.Equal(buf, payload) {
		t.Fatalf("serial to TCP: %x %v", buf, err)
	}
	if _, err = a.Write(payload); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(reader, buf); done <- err }()
	select {
	case err := <-done:
		if err != nil || !bytes.Equal(buf, payload) {
			t.Fatalf("TCP to serial: %x %v", buf, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("TCP to serial timed out")
	}
	if err = e.Capture(comm.Serial, ""); err != nil {
		t.Fatal(err)
	}
	capture, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(capture, payload) {
		t.Fatalf("serial capture: %x %v", capture, err)
	}
}

func TestSoak(t *testing.T) {
	raw := os.Getenv("SCOMM_SOAK_DURATION")
	if raw == "" {
		t.Skip("set SCOMM_SOAK_DURATION to run sustained traffic")
	}
	duration, err := time.ParseDuration(raw)
	if err != nil || duration <= 0 {
		t.Fatal("invalid SCOMM_SOAK_DURATION")
	}
	e := NewEngine(nil)
	defer e.Close()
	c := tcp(t, newServer(t, e))
	d := target(t, e, comm.Network, c.LocalAddr().String())
	if err = e.SetRules([]Rule{replyRule("echo", "^ping ", "pong\n")}); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(c)
	start := time.Now()
	for i := 0; time.Since(start) < duration; i++ {
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err = fmt.Fprintf(c, "ping %d\n", i); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadString('\n')
		if err != nil || line != "pong\n" {
			t.Fatalf("cycle %d: %q %v", i, line, err)
		}
		if err = send(t.Context(), d, SendTask{Bytes: []byte("push\n")}, "soak"); err != nil {
			t.Fatal(err)
		}
		if line, err = reader.ReadString('\n'); err != nil || line != "push\n" {
			t.Fatalf("push %d: %q %v", i, line, err)
		}
		if err = wait(context.Background(), 10*time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	_, _, count := e.Since(0)
	t.Logf("elapsed %s, RX %d frames, TX %d frames", time.Since(start), count[1].RXFrames, count[1].TXFrames)
}
