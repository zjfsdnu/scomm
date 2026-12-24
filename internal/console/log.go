package console

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"scomm_viva/internal/comm"
)

const logLimit = 50_000
const byteLimit = 32 << 20

type LogEntry struct {
	Seq uint64
	comm.Event
}

type Counts struct {
	RX, TX, RXFrames, TXFrames uint64
}

type Recorder struct {
	mu                 sync.Mutex
	entries            [logLimit]LogEntry
	first, size, bytes int
	sequence           uint64
	counts             [2]Counts
	capture            [2]*os.File
	log                *os.File
	logDir, logDay     string
}

func channelIndex(c comm.Channel) int {
	if c == comm.Network {
		return 1
	}
	return 0
}

func (r *Recorder) Add(e comm.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := channelIndex(e.Channel)
	count := &r.counts[i]
	switch e.Kind {
	case "RX":
		count.RX += uint64(len(e.Data))
		count.RXFrames++
	case "TX":
		count.TX += uint64(len(e.Data))
		count.TXFrames++
	}
	r.addLocked(e)
	if err := r.writeLog(e); err != nil {
		r.closeLog()
		r.addLocked(comm.Event{At: time.Now(), Target: e.Target, Kind: "ERR", Message: "写入日志: " + err.Error()})
	}
}

func (r *Recorder) addLocked(e comm.Event) {
	for r.size == len(r.entries) || (r.bytes+len(e.Data) > byteLimit && r.size > 0) {
		r.bytes -= len(r.entries[r.first].Data)
		r.entries[r.first] = LogEntry{}
		r.first = (r.first + 1) % len(r.entries)
		r.size--
	}
	r.sequence++
	r.entries[(r.first+r.size)%len(r.entries)] = LogEntry{r.sequence, e}
	r.size++
	r.bytes += len(e.Data)
}

func (r *Recorder) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.entries[:])
	r.first, r.size, r.bytes = 0, 0, 0
}

func (r *Recorder) ResetCounts() {
	r.mu.Lock()
	r.counts = [2]Counts{}
	r.mu.Unlock()
}

// Since returns immutable records following seq, plus the earliest retained sequence.
func (r *Recorder) Since(seq uint64) ([]LogEntry, uint64, [2]Counts) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size == 0 {
		return nil, r.sequence + 1, r.counts
	}
	first := r.entries[r.first].Seq
	if seq >= r.sequence {
		return nil, first, r.counts
	}
	start := max(seq+1, first)
	result := make([]LogEntry, r.sequence-start+1)
	for i := range result {
		result[i] = r.entries[(r.first+int(start-first)+i)%len(r.entries)]
	}
	return result, first, r.counts
}

func (r *Recorder) Capture(channel comm.Channel, path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := channelIndex(channel)
	if path == "" {
		if r.capture[i] == nil {
			return nil
		}
		file := r.capture[i]
		r.capture[i] = nil
		return file.Close()
	}
	next, err := os.Create(path)
	if err != nil {
		return err
	}
	if r.capture[i] != nil {
		_ = r.capture[i].Close()
	}
	r.capture[i] = next
	return nil
}

// CaptureRaw writes incoming bytes before stream framing.
func (r *Recorder) CaptureRaw(target comm.Target, data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := channelIndex(target.Channel)
	if f := r.capture[i]; f != nil {
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			r.capture[i] = nil
			r.addLocked(comm.Event{At: time.Now(), Target: target, Kind: "ERR", Message: "接收文件: " + err.Error()})
		}
	}
}

func (r *Recorder) Capturing(channel comm.Channel) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.capture[channelIndex(channel)] != nil
}

func (r *Recorder) LogTo(path string, daily bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeLog()
	if path == "" {
		return nil
	}
	if daily {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		r.logDir = path
		if err := r.rotate(time.Now()); err != nil {
			r.closeLog()
			return err
		}
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	r.log = f
	return err
}

func (r *Recorder) rotate(at time.Time) error {
	day := at.Format("2006-01-02")
	if r.logDay == day {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(r.logDir, "scomm-"+day+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if r.log != nil {
		_ = r.log.Close()
	}
	r.log, r.logDay = f, day
	return nil
}

func (r *Recorder) writeLog(e comm.Event) error {
	if r.logDir != "" {
		if err := r.rotate(e.At); err != nil {
			return err
		}
	}
	if r.log == nil || e.Kind == "STATE" {
		return nil
	}
	row := struct {
		Time      time.Time    `json:"time"`
		Channel   comm.Channel `json:"channel"`
		Peer      string       `json:"peer,omitempty"`
		Direction string       `json:"direction"`
		Origin    string       `json:"origin,omitempty"`
		Hex       string       `json:"hex,omitempty"`
		Message   string       `json:"message,omitempty"`
	}{e.At, e.Channel, e.Peer, e.Kind, e.Origin, HexText(e.Data), e.Message}
	if err := json.NewEncoder(r.log).Encode(row); err != nil {
		return fmt.Errorf("%s: %w", r.log.Name(), err)
	}
	return nil
}

func (r *Recorder) closeLog() {
	if r.log != nil {
		_ = r.log.Close()
	}
	r.log, r.logDir, r.logDay = nil, "", ""
}

func (r *Recorder) Close() {
	_ = r.Capture(comm.Serial, "")
	_ = r.Capture(comm.Network, "")
	_ = r.LogTo("", false)
}
