// Package comm owns the lifetime and routing of serial and network links.
package comm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

var destinationSequence atomic.Uint64

type Channel string

const (
	Serial   Channel = "串口"
	Network  Channel = "网络"
	AllPeers         = "*"
)

type Target struct {
	Channel Channel
	Peer    string
	// ID binds a target to the current socket or serial port across reconnects.
	ID uint64
}

type Event struct {
	At time.Time
	Target
	Kind     string
	Datagram bool
	Origin   string
	Data     []byte
	Message  string
}

type State struct {
	Status string
	Local  string
	Mode   string
	Peers  []Target
}

type stream interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

type peer struct {
	conn  stream
	id    uint64
	label string
	write sync.Mutex
}

type Session struct {
	ctx     context.Context
	cancel  context.CancelFunc
	channel Channel
	framing Framing
	emit    func(Event)
	raw     func(Target, []byte)

	mu                  sync.Mutex
	status, local, mode string
	family              string
	peers               map[string]*peer
	listener            net.Listener
	udp                 *net.UDPConn
	udpWrite            sync.Mutex
	udpID               uint64
	port                modemPort
	serialWriteChunk    int

	done     chan struct{}
	children sync.WaitGroup
}

func start(parent context.Context, channel Channel, mode string, framing Framing, emit func(Event), raw func(Target, []byte), run func(*Session) error) *Session {
	ctx, cancel := context.WithCancel(parent)
	s := &Session{ctx: ctx, cancel: cancel, channel: channel, framing: framing, emit: emit, raw: raw,
		status: "正在打开", mode: mode, peers: make(map[string]*peer), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		err := run(s)
		s.Stop()
		s.children.Wait()
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
			s.event(Target{Channel: channel}, "ERR", "", nil, err.Error())
		}
		s.setState("已关闭", "")
	}()
	return s
}

func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := State{Status: s.status, Local: s.local, Mode: s.mode}
	for key, p := range s.peers {
		state.Peers = append(state.Peers, Target{s.channel, key, p.id})
	}
	return state
}

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) setState(status, local string) {
	s.mu.Lock()
	s.status, s.local = status, local
	s.mu.Unlock()
	s.event(Target{Channel: s.channel}, "STATE", "", nil, "")
}

func (s *Session) event(to Target, kind, origin string, data []byte, message string) {
	if s.emit != nil {
		s.emit(Event{At: time.Now(), Target: to, Kind: kind, Origin: origin, Data: append([]byte(nil), data...), Message: message, Datagram: s.mode == "UDP"})
	}
}

func (s *Session) Stop() {
	s.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		_ = s.listener.Close()
	}
	if s.udp != nil {
		_ = s.udp.Close()
	}
	for _, p := range s.peers {
		_ = p.conn.Close()
	}
}

func (s *Session) add(key string, conn stream) (*peer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		_ = conn.Close()
		return nil, false
	}
	p := &peer{conn: conn, id: destinationSequence.Add(1), label: key}
	s.peers[key] = p
	return p, true
}

func (s *Session) remove(p *peer) {
	_ = p.conn.Close()
	s.mu.Lock()
	if s.peers[p.label] == p {
		delete(s.peers, p.label)
	}
	s.mu.Unlock()
	s.event(Target{s.channel, p.label, p.id}, "STATE", "", nil, "")
}

func (s *Session) read(p *peer) error {
	defer s.remove(p)
	target := Target{s.channel, p.label, p.id}
	f := framer{Framing: s.framing}
	emit := func(data []byte) { s.event(target, "RX", "", data, "") }
	defer f.flush(emit)
	buf := make([]byte, 32*1024)
	for s.ctx.Err() == nil {
		deadline := time.Time{}
		if len(f.pending) > 0 && f.Idle > 0 {
			deadline = time.Now().Add(f.Idle)
		}
		if err := p.conn.SetReadDeadline(deadline); err != nil {
			return err
		}
		n, err := p.conn.Read(buf)
		if n > 0 {
			if s.raw != nil {
				s.raw(target, buf[:n])
			}
			f.push(buf[:n], emit)
		}
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				f.flush(emit)
				continue
			}
			return err
		}
	}
	return s.ctx.Err()
}

func (s *Session) Disconnect(target Target) {
	s.mu.Lock()
	p := s.peers[target.Peer]
	s.mu.Unlock()
	if p != nil && p.id == target.ID {
		_ = p.conn.Close()
	}
}

// Resolve freezes the selected destinations for a send job.
func (s *Session) Resolve(key string) ([]Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil, errors.New("连接已关闭")
	}
	if s.udp != nil {
		if key == "" {
			return nil, errors.New("请输入 UDP 目标地址")
		}
		return []Target{{s.channel, key, s.udpID}}, nil
	}
	var targets []Target
	for label, p := range s.peers {
		if key == AllPeers || key == label || (key == "" && s.mode != "TCP Server") {
			targets = append(targets, Target{s.channel, label, p.id})
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("请选择已连接的发送目标")
	}
	return targets, nil
}

func (s *Session) Send(ctx context.Context, target Target, data []byte, origin string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.ctx.Err(); err != nil {
		return errors.New("连接已关闭")
	}
	s.mu.Lock()
	p := s.peers[target.Peer]
	udp, udpID, family, limit := s.udp, s.udpID, s.family, s.serialWriteChunk
	s.mu.Unlock()
	if udp != nil && udpID == target.ID {
		resolveContext, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		addr, err := resolveUDP(resolveContext, target.Peer, family)
		if err != nil {
			return err
		}
		s.udpWrite.Lock()
		defer s.udpWrite.Unlock()
		if err := udp.SetWriteDeadline(writeDeadline(ctx)); err != nil {
			return err
		}
		n, err := udp.WriteToUDPAddrPort(data, addr)
		if n > 0 || err == nil {
			s.event(target, "TX", origin, data[:n], "")
		}
		return err
	}
	if p == nil || p.id != target.ID {
		return errors.New("发送目标已断开")
	}
	p.write.Lock()
	defer p.write.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	var result error
	total := 0
	for total < len(data) {
		if err := ctx.Err(); err != nil {
			result = err
			break
		}
		if err := p.conn.SetWriteDeadline(writeDeadline(ctx)); err != nil {
			result = err
			break
		}
		end := len(data)
		if limit > 0 {
			end = min(total+limit, end)
		}
		n, err := p.conn.Write(data[total:end])
		total += n
		if err != nil {
			result = err
			break
		}
		if n == 0 {
			result = io.ErrShortWrite
			break
		}
	}
	if total > 0 {
		s.event(target, "TX", origin, data[:total], "")
	}
	if result != nil {
		return fmt.Errorf("%s: %w", target.Peer, result)
	}
	return nil
}

func writeDeadline(ctx context.Context) time.Time {
	deadline := time.Now().Add(2 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		return end
	}
	return deadline
}
