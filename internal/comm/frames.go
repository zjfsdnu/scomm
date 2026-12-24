package comm

import (
	"bytes"
	"time"
)

// Framing applies to streams only. Delimiters are included in delivered frames.
type Framing struct {
	Max  int
	Idle time.Duration
	End  []byte
}

type framer struct {
	Framing
	pending []byte
}

func (f *framer) push(data []byte, emit func([]byte)) {
	if f.Max <= 0 {
		f.Max = 4096
	}
	if f.Idle == 0 && len(f.End) == 0 {
		for len(data) > 0 {
			n := min(len(data), f.Max)
			emit(data[:n])
			data = data[n:]
		}
		return
	}
	f.pending = append(f.pending, data...)
	for len(f.pending) > 0 {
		n := 0
		if len(f.End) != 0 {
			if i := bytes.Index(f.pending[:min(len(f.pending), f.Max)], f.End); i >= 0 {
				n = i + len(f.End)
			}
		}
		if n == 0 && len(f.pending) >= f.Max {
			n = f.Max
		}
		if n == 0 {
			break
		}
		emit(f.pending[:n])
		f.pending = f.pending[n:]
	}
}

func (f *framer) flush(emit func([]byte)) {
	if len(f.pending) > 0 {
		emit(f.pending)
		f.pending = nil
	}
}
