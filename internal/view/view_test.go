package view

import (
	"io"
	"net"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/vivaui/viva/headless"

	"scomm_viva/internal/comm"
	"scomm_viva/internal/console"
)

func TestWorkspaceLayouts(t *testing.T) {
	for _, width := range []int{820, 1280} {
		settings := console.Defaults()
		settings.Width = width
		m := New(settings, "", "")
		t.Cleanup(m.Close)
		s, err := headless.Open(m.Config(), nil, headless.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		for _, name := range []string{"打开串口", "发送", "网络设置", "设置", "文件", "深色"} {
			if err := s.Expect("exists", name); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Expect("text", "v"+Version); err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"网络设置", "深色", "文件", "接收文件和日志"} {
			if err := s.ClickLabel(action); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Expect("text", "接收文件和日志"); err != nil {
			t.Fatal(err)
		}
		if err := s.Keys("Escape"); err != nil {
			t.Fatal(err)
		}
		if err := s.Expect("layout", "clean"); err != nil {
			path := filepath.Join(t.TempDir(), "layout.png")
			_ = s.Screenshot(path)
			t.Fatalf("%d: %v", width, err)
		}
	}
}

func TestNetworkWorkspace(t *testing.T) {
	settings := console.Defaults()
	settings.Network.Mode = "TCP Server"
	settings.Network.Local = "127.0.0.1:0"
	settings.Quick = []console.Command{{Name: "查询版本", Enabled: true, Payload: console.Payload{Format: "文本", Encoding: "UTF-8", Suffix: "CRLF", Data: "AT+GMR", Checksum: "无"}}}
	m := New(settings, "", "")
	t.Cleanup(m.Close)
	s, err := headless.Open(m.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	click := func(label string) {
		t.Helper()
		if err := s.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	click("网络设置")
	click("打开网络")
	if err := s.Expect("text", "网络 · 监听中", "within", "3000"); err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", m.states[1].Local, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.Write([]byte("ready\r\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.Expect("text", "ready", "within", "3000"); err != nil {
		t.Fatal(err)
	}
	click("TCP 发送目标")
	click(c.LocalAddr().String())
	click("网络发送")
	click("发送内容")
	if err = s.Type("AT+GMR"); err != nil {
		t.Fatalf("%v; focused=%v, editor=%v", err, s.Driver().Snapshot().Focused, s.Tree("发送内容"))
	}
	if err = s.Keys("Shift+Enter"); err != nil {
		t.Fatal(err)
	}
	if err = s.Type("AT"); err != nil {
		t.Fatal(err)
	}
	if err = s.Keys("Enter"); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	got := make([]byte, 9)
	if _, err = io.ReadFull(c, got); err != nil || string(got) != "AT+GMR\nAT" {
		t.Fatalf("send: %q %v", got, err)
	}
	if err := s.Expect("text", "TX 9 B", "within", "3000"); err != nil {
		t.Fatal(err)
	}
}

func TestEditableSerialControlsAndSeparateSettings(t *testing.T) {
	m := New(console.Defaults(), "", "")
	m.ports = []string{"COM3", "COM8"}
	t.Cleanup(m.Close)
	s, err := headless.Open(m.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	click := func(name string) {
		t.Helper()
		if err := s.ClickLabel(name); err != nil {
			t.Fatal(err)
		}
	}
	keys := func(key string) {
		t.Helper()
		if err := s.Keys(key); err != nil {
			t.Fatal(err)
		}
	}
	click("串口号列表")
	click("COM8")
	if m.cfg.Serial.Path != "COM8" {
		t.Fatalf("port preset: %s", m.cfg.Serial.Path)
	}
	click("波特率列表")
	if err := s.Expect("layout", "clean"); err != nil {
		t.Fatal(err)
	}
	click("9600")
	if m.cfg.Serial.Baud != "9600" {
		t.Fatalf("baud preset: %s", m.cfg.Serial.Baud)
	}
	selectAll := "Ctrl+A"
	if runtime.GOOS == "darwin" {
		selectAll = "Cmd+A"
	}
	click("串口号")
	keys(selectAll)
	if err := s.Type("COM41"); err != nil {
		t.Fatal(err)
	}
	click("波特率")
	keys(selectAll)
	if err := s.Type("250000"); err != nil {
		t.Fatal(err)
	}
	if m.cfg.Serial.Path != "COM41" || m.cfg.Serial.Baud != "250000" {
		t.Fatalf("typed port and baud: %+v", m.cfg.Serial)
	}
	click("分包…")
	if err := s.Expect("exists", "最大包长（字节）"); err != nil {
		t.Fatal(err)
	}
	if err := s.Expect("absent", "自动追加校验"); err != nil {
		t.Fatal(err)
	}
	keys("Escape")
	click("附加位…")
	if err := s.Expect("exists", "自动追加校验"); err != nil {
		t.Fatal(err)
	}
	if err := s.Expect("absent", "最大包长（字节）"); err != nil {
		t.Fatal(err)
	}
}

func TestSendFormatAndChannelFollowTabs(t *testing.T) {
	settings := console.Defaults()
	settings.Drafts[0].Data = "AB"
	settings.Drafts[1] = console.Payload{Data: "43 44", Format: "HEX", Encoding: "UTF-8", Suffix: "无", Checksum: "无"}
	m := New(settings, "", "")
	t.Cleanup(m.Close)
	s, err := headless.Open(m.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	click := func(name string) {
		t.Helper()
		if err := s.ClickLabel(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Expect("state", "发送内容", "value=AB"); err != nil {
		t.Fatal(err)
	}
	if err := s.Expect("exists", "内容换行"); err != nil {
		t.Fatal(err)
	}
	click("内容换行")
	click("CRLF")
	if m.cfg.Drafts[0].Newline != "CRLF" {
		t.Fatalf("newline setting: %+v", m.cfg.Drafts[0])
	}
	click("HEX")
	if m.cfg.Drafts[0].Format != "HEX" || m.cfg.Drafts[0].Data != "41 42" {
		t.Fatalf("ASCII to HEX: %+v", m.cfg.Drafts[0])
	}
	if err := s.Expect("state", "发送内容", "value=41 42"); err != nil {
		t.Fatal(err)
	}
	if err := s.Expect("absent", "内容换行"); err != nil {
		t.Fatal(err)
	}
	click("ASCII")
	if m.cfg.Drafts[0].Format != "文本" || m.cfg.Drafts[0].Data != "AB" {
		t.Fatalf("HEX to ASCII: %+v", m.cfg.Drafts[0])
	}
	click("网络设置")
	if m.tab != comm.Network || m.sendChannel != comm.Network {
		t.Fatalf("network tab did not switch send channel: tab=%s send=%s", m.tab, m.sendChannel)
	}
	if err := s.Expect("state", "发送内容", "value=43 44"); err != nil {
		t.Fatal(err)
	}
	click("串口发送")
	if m.tab != comm.Serial || m.sendChannel != comm.Serial {
		t.Fatalf("send tab did not switch settings tab: tab=%s send=%s", m.tab, m.sendChannel)
	}
	if err := s.Expect("state", "发送内容", "value=AB"); err != nil {
		t.Fatal(err)
	}
}

func TestQuickCommandNewlineOption(t *testing.T) {
	settings := console.Defaults()
	settings.Quick = []console.Command{{Name: "多行", Enabled: true, Payload: console.Payload{
		Format: "文本", Encoding: "UTF-8", Suffix: "无", Checksum: "无", Data: "a\nb"}}}
	m := New(settings, "", "")
	t.Cleanup(m.Close)
	s, err := headless.Open(m.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	click := func(name string) {
		t.Helper()
		if err := s.ClickLabel(name); err != nil {
			t.Fatal(err)
		}
	}
	click("快捷指令")
	click("编辑")
	if err := s.Expect("exists", "内容换行"); err != nil {
		t.Fatal(err)
	}
	click("内容换行")
	click("CRLF")
	click("保存指令")
	if m.cfg.Quick[0].Newline != "CRLF" {
		t.Fatalf("quick command newline: %+v", m.cfg.Quick[0])
	}
	got, err := m.cfg.Quick[0].Bytes()
	if err != nil || string(got) != "a\r\nb" {
		t.Fatalf("quick command bytes: %q %v", got, err)
	}
}
