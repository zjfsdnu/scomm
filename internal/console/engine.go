package console

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"sync"
	"time"

	"scomm_viva/internal/comm"
)

type Destination struct {
	Session *comm.Session
	Targets []comm.Target
}

type compiledRule struct {
	match func([]byte) bool
	reply []byte
	delay time.Duration
}

type SendTask struct {
	Bytes []byte
	Delay time.Duration
}

type Bridge struct {
	Serial, Network Destination
	Up, Down        bool
}

type queued struct {
	ctx    context.Context
	dest   Destination
	task   SendTask
	origin string
	bridge *Bridge
}

type Engine struct {
	Recorder
	ctx    context.Context
	cancel context.CancelFunc
	wake   func()

	mu             sync.Mutex
	sessions       [2]*comm.Session
	stopJob        [2]context.CancelFunc
	fileSending    [2]bool
	automationBusy [2]int
	progress       [2]string
	rules          []compiledRule
	ruleContext    context.Context
	cancelRules    context.CancelFunc
	bridge         *Bridge
	forwards       chan queued
	replies        chan queued
	workers        sync.WaitGroup
	timerMu        sync.Mutex
	timer          *time.Timer
}

func NewEngine(wake func()) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{ctx: ctx, cancel: cancel, wake: wake, forwards: make(chan queued, 128), replies: make(chan queued, 128)}
	e.workers.Go(func() { e.process(e.forwards) })
	e.workers.Go(func() { e.process(e.replies) })
	return e
}

func (e *Engine) notify() {
	if e.wake == nil {
		return
	}
	e.timerMu.Lock()
	defer e.timerMu.Unlock()
	if e.timer == nil && e.ctx.Err() == nil {
		e.timer = time.AfterFunc(33*time.Millisecond, func() {
			e.timerMu.Lock()
			e.timer = nil
			e.timerMu.Unlock()
			if e.ctx.Err() == nil {
				e.wake()
			}
		})
	}
}

func (e *Engine) report(channel comm.Channel, err error) {
	e.record(comm.Event{At: time.Now(), Target: comm.Target{Channel: channel}, Kind: "ERR", Message: err.Error()})
}

func (e *Engine) record(event comm.Event) {
	if event.Kind != "STATE" {
		e.Add(event)
	}
	e.notify()
	if event.Kind != "RX" {
		return
	}
	e.mu.Lock()
	s := e.sessions[channelIndex(event.Channel)]
	rules, ruleContext := e.rules, e.ruleContext
	e.mu.Unlock()
	for _, rule := range rules {
		if rule.match(event.Data) && s != nil {
			job := queued{ctx: ruleContext, dest: Destination{s, []comm.Target{event.Target}}, task: SendTask{rule.reply, rule.delay}, origin: "自动应答"}
			select {
			case e.replies <- job:
			default:
				e.report(event.Channel, errors.New("自动应答队列已满"))
			}
			return
		}
	}
}

func (e *Engine) raw(from comm.Target, b []byte) {
	e.CaptureRaw(from, b)
	e.mu.Lock()
	bridge := e.bridge
	e.mu.Unlock()
	if bridge == nil {
		return
	}
	var dest Destination
	switch {
	case bridge.Up && from.Channel == comm.Serial && from == bridge.Serial.Targets[0]:
		dest = bridge.Network
	case bridge.Down && from.Channel == comm.Network && from == bridge.Network.Targets[0]:
		dest = bridge.Serial
	default:
		return
	}
	select {
	case e.forwards <- queued{dest: dest, task: SendTask{Bytes: bytes.Clone(b)}, origin: "透传", bridge: bridge}:
	default:
		e.pauseBridge(bridge, errors.New("透传队列已满，转发已暂停"))
	}
}

func (e *Engine) process(queue <-chan queued) {
	for {
		select {
		case <-e.ctx.Done():
			return
		case item := <-queue:
			index := channelIndex(item.dest.Targets[0].Channel)
			e.mu.Lock()
			active := !e.fileSending[index] && (item.bridge == nil || e.bridge == item.bridge)
			if active {
				e.automationBusy[index]++
			}
			e.mu.Unlock()
			if !active {
				continue
			}
			ctx := item.ctx
			if ctx == nil {
				ctx = e.ctx
			}
			err := send(ctx, item.dest, item.task, item.origin)
			e.mu.Lock()
			e.automationBusy[index]--
			e.mu.Unlock()
			if err != nil && ctx.Err() == nil {
				if item.bridge != nil {
					e.pauseBridge(item.bridge, fmt.Errorf("透传暂停: %w", err))
				} else {
					e.report(item.dest.Targets[0].Channel, err)
				}
			}
		}
	}
}

func (e *Engine) pauseBridge(bridge *Bridge, err error) {
	e.mu.Lock()
	active := e.bridge == bridge
	if active {
		e.bridge = nil
	}
	e.mu.Unlock()
	if active {
		e.report(comm.Network, err)
	}
}

func (e *Engine) SetBridge(bridge *Bridge) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if bridge != nil && (e.fileSending[0] || e.fileSending[1]) {
		return errors.New("请等待文件发送完成")
	}
	e.bridge = bridge
	e.notify()
	return nil
}

func (e *Engine) BridgeActive() bool {
	e.mu.Lock()
	bridge := e.bridge
	e.mu.Unlock()
	if bridge == nil {
		return false
	}
	for _, d := range []Destination{bridge.Serial, bridge.Network} {
		current, err := d.Session.Resolve(d.Targets[0].Peer)
		if err != nil || len(current) != 1 || current[0] != d.Targets[0] {
			e.pauseBridge(bridge, errors.New("透传暂停，原连接已断开"))
			return false
		}
	}
	return true
}

func ValidateRules(rules []Rule) error {
	rules = append([]Rule(nil), rules...)
	for i := range rules {
		rules[i].Enabled = true
	}
	_, err := compileRules(rules)
	return err
}

func compileRules(rules []Rule) ([]compiledRule, error) {
	var compiled []compiledRule
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if r.Match == "" || r.DelayMS < 0 || r.DelayMS > 600000 {
			return nil, fmt.Errorf("%s 的匹配内容或延迟无效", r.Name)
		}
		item := compiledRule{delay: time.Duration(r.DelayMS) * time.Millisecond}
		var err error
		item.reply, err = r.Payload.Bytes()
		if err != nil || len(item.reply) == 0 {
			return nil, fmt.Errorf("%s 的回复内容无效", r.Name)
		}
		switch r.MatchMode {
		case "正则":
			expr, err := regexp.Compile(r.Match)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.Name, err)
			}
			item.match = func(data []byte) bool { return expr.MatchString(Decode(data, r.Encoding)) }
		case "HEX":
			b, err := Hex(r.Match)
			if err != nil || len(b) == 0 {
				return nil, fmt.Errorf("%s 的 HEX 匹配内容无效", r.Name)
			}
			item.match = func(data []byte) bool { return bytes.Contains(data, b) }
		default:
			b, err := textBytes(r.Match, r.Encoding, r.Escapes)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.Name, err)
			}
			item.match = func(data []byte) bool { return bytes.Contains(data, b) }
		}
		compiled = append(compiled, item)
	}
	return compiled, nil
}

func (e *Engine) SetRules(rules []Rule) error {
	compiled, err := compileRules(rules)
	if err != nil {
		return err
	}
	e.mu.Lock()
	if len(compiled) != 0 && (e.fileSending[0] || e.fileSending[1]) {
		e.mu.Unlock()
		return errors.New("请等待文件发送完成")
	}
	if e.cancelRules != nil {
		e.cancelRules()
	}
	e.ruleContext, e.cancelRules = context.WithCancel(e.ctx)
	e.rules = compiled
	e.mu.Unlock()
	return nil
}

func (e *Engine) OpenSerial(config comm.SerialConfig, framing comm.Framing) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sessions[0] = comm.OpenSerial(e.ctx, config, framing, e.record, e.raw)
}

func (e *Engine) OpenNetwork(config comm.NetworkConfig, framing comm.Framing) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sessions[1] = comm.OpenNetwork(e.ctx, config, framing, e.record, e.raw)
}

func (e *Engine) Session(channel comm.Channel) *comm.Session {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessions[channelIndex(channel)]
}

func (e *Engine) Destination(channel comm.Channel, key string) (Destination, error) {
	s := e.Session(channel)
	if s == nil {
		return Destination{}, errors.New("请先打开连接")
	}
	targets, err := s.Resolve(key)
	return Destination{s, targets}, err
}

func (e *Engine) Cancel(channel comm.Channel) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cancel := e.stopJob[channelIndex(channel)]; cancel != nil {
		cancel()
	}
}

func (e *Engine) Progress(channel comm.Channel) (bool, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := channelIndex(channel)
	return e.stopJob[i] != nil, e.progress[i]
}

func wait(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func send(ctx context.Context, d Destination, t SendTask, origin string) error {
	if err := wait(ctx, t.Delay); err != nil {
		return err
	}
	var failures []error
	for _, target := range d.Targets {
		if err := d.Session.Send(ctx, target, t.Bytes, origin); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (e *Engine) Sequence(d Destination, tasks []SendTask, count int, interval time.Duration, origin string) error {
	if len(tasks) == 0 {
		return errors.New("没有已启用的数据")
	}
	return e.job(d, false, func(ctx context.Context, progress func(string)) error {
		for n := 0; count == 0 || n < count; n++ {
			if n > 0 {
				if err := wait(ctx, interval); err != nil {
					return err
				}
			}
			for i, t := range tasks {
				if err := send(ctx, d, t, origin); err != nil {
					return err
				}
				if count != 1 || len(tasks) > 1 {
					progress(fmt.Sprintf("第 %d 轮 · %d/%d", n+1, i+1, len(tasks)))
				}
			}
		}
		return nil
	})
}

func (e *Engine) File(d Destination, path string, chunkSize int, gap time.Duration) error {
	return e.job(d, true, func(ctx context.Context, progress func(string)) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("只能发送普通文件")
		}
		buf := make([]byte, chunkSize)
		var sent int64
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := f.Read(buf)
			if n > 0 {
				if sent > 0 {
					if err := wait(ctx, gap); err != nil {
						return err
					}
				}
				if err := send(ctx, d, SendTask{Bytes: buf[:n]}, "文件"); err != nil {
					return err
				}
				sent += int64(n)
				progress(fmt.Sprintf("文件 %d / %d B", sent, info.Size()))
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
		}
	})
}

func (e *Engine) job(d Destination, file bool, run func(context.Context, func(string)) error) error {
	channel := d.Targets[0].Channel
	i := channelIndex(channel)
	e.mu.Lock()
	if e.stopJob[i] != nil {
		e.mu.Unlock()
		return errors.New("此通道已有发送任务")
	}
	if file && (len(e.rules) != 0 || e.bridge != nil || e.automationBusy[i] > 0) {
		e.mu.Unlock()
		return errors.New("发送文件前请关闭自动应答和透传并等待当前发送完成")
	}
	e.fileSending[i] = file
	ctx, cancel := context.WithCancel(e.ctx)
	e.stopJob[i], e.progress[i] = cancel, "发送中"
	e.mu.Unlock()
	e.notify()
	e.workers.Go(func() {
		defer cancel()
		err := run(ctx, func(label string) {
			e.mu.Lock()
			e.progress[i] = label
			e.mu.Unlock()
			e.notify()
		})
		e.mu.Lock()
		e.stopJob[i], e.progress[i], e.fileSending[i] = nil, "", false
		e.mu.Unlock()
		switch {
		case ctx.Err() != nil:
			e.record(comm.Event{At: time.Now(), Target: comm.Target{Channel: channel}, Kind: "INFO", Message: "发送已停止"})
		case err != nil:
			e.report(channel, err)
		default:
			e.notify()
		}
	})
	return nil
}

func (e *Engine) Close() {
	e.cancel()
	for _, channel := range []comm.Channel{comm.Serial, comm.Network} {
		if s := e.Session(channel); s != nil {
			s.Stop()
			<-s.Done()
		}
	}
	e.workers.Wait()
	e.timerMu.Lock()
	if e.timer != nil {
		e.timer.Stop()
	}
	e.timerMu.Unlock()
	e.Recorder.Close()
}

func UDPRemote(host string) (string, error) {
	addr, err := net.ResolveUDPAddr("udp", host)
	if err != nil {
		return "", err
	}
	if addr.IP == nil || addr.Port == 0 {
		return "", errors.New("请输入 UDP 目标主机和端口")
	}
	return addr.String(), nil
}
