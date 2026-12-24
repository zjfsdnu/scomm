package comm

import (
	"context"
	"errors"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	serial "samuelks.com/serial"
)

type SerialConfig struct {
	Path, Baud, Bits, Stop, Parity, Flow string
	DTR, RTS                             bool
}

type modemPort interface {
	SetDTR(bool) error
	SetRTS(bool) error
	ModemStatus() (serial.ModemStatus, error)
}

func SerialPorts() ([]string, error) {
	ports, err := serial.Ports()
	var list []string
	for _, p := range ports {
		if runtime.GOOS == "darwin" && !strings.HasPrefix(p.Path, "/dev/cu.") {
			continue
		}
		list = append(list, p.Path)
	}
	sort.Strings(list)
	return list, err
}

func OpenSerial(ctx context.Context, c SerialConfig, framing Framing, emit func(Event), raw func(Target, []byte)) *Session {
	return start(ctx, Serial, "serial", framing, emit, raw, func(s *Session) error {
		baud, err := strconv.Atoi(c.Baud)
		if err != nil || baud < 1 {
			return errors.New("请输入有效的波特率")
		}
		bits, err := strconv.Atoi(c.Bits)
		if err != nil || bits < 5 || bits > 8 {
			return errors.New("数据位必须为 5 至 8")
		}
		parity := map[string]serial.Parity{"NONE": serial.NoParity, "ODD": serial.OddParity, "EVEN": serial.EvenParity, "MARK": serial.MarkParity, "SPACE": serial.SpaceParity}
		stop := map[string]serial.StopBits{"1": serial.OneStopBit, "1.5": serial.OnePointFiveStopBits, "2": serial.TwoStopBits}
		flow := map[string]serial.FlowControl{"NONE": serial.NoFlowControl, "RTS/CTS": serial.RTSCTS, "XON/XOFF": serial.XONXOFF, "DTR/DSR": serial.DSRDTR}
		opts := serial.Options{DTR: &c.DTR, RTS: &c.RTS}
		if c.Flow == "RTS/CTS" {
			opts.RTS = nil
		}
		if c.Flow == "DTR/DSR" {
			opts.DTR = nil
		}
		mode := serial.Mode{BaudRate: baud, DataBits: bits, Parity: parity[c.Parity], StopBits: stop[c.Stop], FlowControl: flow[c.Flow]}
		port, err := opts.Open(s.ctx, c.Path, mode)
		if errors.Is(err, syscall.ENOTTY) {
			// Pseudo terminals do not implement modem output control.
			port, err = (&serial.Options{}).Open(s.ctx, c.Path, mode)
		}
		if err != nil {
			return err
		}
		defer port.Close()
		p, ok := s.add(c.Path, port)
		if !ok {
			return s.ctx.Err()
		}
		s.mu.Lock()
		s.port = port
		s.serialWriteChunk = max(1, baud/(bits+4))
		s.mu.Unlock()
		s.setState("已打开", c.Path)
		err = s.read(p)
		s.mu.Lock()
		s.port = nil
		s.mu.Unlock()
		return err
	})
}

func (s *Session) Signals() (serial.ModemStatus, error) {
	s.mu.Lock()
	port := s.port
	s.mu.Unlock()
	if port == nil {
		return serial.ModemStatus{}, errors.New("串口未打开")
	}
	return port.ModemStatus()
}

func (s *Session) SetSignal(line string, on bool) error {
	s.mu.Lock()
	port := s.port
	s.mu.Unlock()
	if port == nil {
		return errors.New("串口未打开")
	}
	switch line {
	case "DTR":
		return port.SetDTR(on)
	case "RTS":
		return port.SetRTS(on)
	default:
		return errors.New("未知控制信号")
	}
}
