package console

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"scomm_viva/internal/comm"
)

type Command struct {
	Name string
	Payload
	Enabled  bool
	DelayMS  int
	Shortcut string
}

type Rule struct {
	Command
	MatchMode, Match string
}

type History struct {
	At      time.Time
	Channel comm.Channel
	Payload Payload
}

type Settings struct {
	Serial                                 comm.SerialConfig
	Network                                comm.NetworkConfig
	EnterSend                              bool
	Dark, HideTools                        bool
	Width, Height, SidebarWidth, ToolWidth int
	Follow, Timestamp, Hex, Wrap, HideRX   bool
	RXEncoding                             string
	FrameMax, FrameIdle, LoopMS, Repeat    string
	FrameEnd                               string
	Drafts                                 [2]Payload
	Quick, Batch                           []Command
	Rules                                  []Rule
	History                                []History
}

func Defaults() Settings {
	return Settings{
		Serial:  comm.SerialConfig{Baud: "115200", Bits: "8", Stop: "1", Parity: "NONE", Flow: "NONE"},
		Network: comm.NetworkConfig{Mode: "TCP Client", Family: "IPv4", Local: "127.0.0.1:0", Remote: "127.0.0.1:8080", Filter: "关闭"},
		Width:   1280, Height: 800, ToolWidth: 264, HideTools: true, EnterSend: true, Follow: true, Timestamp: true, Wrap: true, RXEncoding: "UTF-8",
		FrameMax: "4096", FrameIdle: "20", LoopMS: "1000", Repeat: "1",
		Drafts: [2]Payload{{Format: "文本", Encoding: "UTF-8", Suffix: "无", Checksum: "无", Newline: "LF"}, {Format: "文本", Encoding: "UTF-8", Suffix: "无", Checksum: "无", Newline: "LF"}},
	}
}

func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "SCOMMViva", "config.json"), nil
}

func Load(path string) (Settings, error) {
	settings := Defaults()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	if err = json.Unmarshal(b, &settings); err != nil {
		return Defaults(), err
	}
	return settings, nil
}

func Save(path string, settings Settings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".scomm-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
