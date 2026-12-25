package view

import (
	"io"
	"net"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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
		if s.HasText(Version) || strings.Contains(m.WindowConfig().Title, Version) {
			t.Fatal("main window displays the version")
		}
		if err := s.ClickLabel("帮助"); err != nil {
			t.Fatal(err)
		}
		if err := s.Expect("text", Version); err != nil {
			t.Fatal(err)
		}
		if err := s.Keys("Escape"); err != nil {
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
	response := "RTSP/1.0 200 OK\r\nCSeq: 2\r\nContent-Type: application/sdp\r\n\r\nv=0\r\nm=video 0 RTP/AVP 96\r\n"
	if _, err = io.WriteString(c, response); err != nil {
		t.Fatal(err)
	}
	if err := s.Expect("text", "m=video 0 RTP/AVP 96", "within", "3000"); err != nil {
		t.Fatal(err)
	}
	click("按宽度换行")
	if m.cfg.Wrap {
		t.Fatal("width wrapping is still enabled")
	}
	if err := s.Expect("text", "Content-Type: application/sdp"); err != nil {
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

func TestReceiveLogContentNewlines(t *testing.T) {
	m := New(console.Defaults(), "", "")
	t.Cleanup(m.Close)
	m.logQuery = "content-type"
	m.records = []console.LogEntry{{Seq: 1, Event: comm.Event{
		Target: comm.Target{Channel: comm.Network, Peer: "127.0.0.1:8554"}, Kind: "RX",
		Data: []byte("RTSP/1.0 200 OK\r\nContent-Type: application/sdp\r\n\r\nv=0\nm=video 0 RTP/AVP 96\ra=control:trackID=0\r\n"),
		At:   time.Date(2026, time.December, 25, 9, 0, 7, 419000000, time.UTC),
	}}}
	m.rebuild()
	assertRows := func(want []string) {
		t.Helper()
		var rows []string
		for n := m.logSource.First(); n < m.logSource.First()+m.logSource.Count(); n++ {
			rows = append(rows, m.logSource.Line(n))
		}
		if !slices.Equal(rows, want) {
			t.Fatalf("received rows = %q, want %q", rows, want)
		}
	}
	assertRows([]string{
		"09:00:07.419  RX    网络 · 127.0.0.1:8554   RTSP/1.0 200 OK",
		"Content-Type: application/sdp", "", "v=0", "m=video 0 RTP/AVP 96", "a=control:trackID=0",
	})

	m.cfg.Timestamp = false
	m.logQuery = ""
	m.records = nil
	m.rebuild()
	appendFrame := func(peer, data string, datagram bool) {
		m.appendLog(console.LogEntry{Event: comm.Event{
			Target: comm.Target{Channel: comm.Network, Peer: peer}, Kind: "RX", Data: []byte(data), Datagram: datagram,
		}})
	}
	appendFrame("stream", "first\r", false)
	appendFrame("other", "\nseparate", false)
	appendFrame("stream", "\nsecond\r", false)
	appendFrame("stream", "\n", false)
	appendFrame("udp", "first datagram\r", true)
	appendFrame("udp", "\nsecond datagram", true)
	assertRows([]string{"first", "", "separate", "second", "first datagram", "", "second datagram"})

	m.cfg.Hex = true
	m.rebuild()
	appendFrame("stream", "a\r\nb", false)
	assertRows([]string{"61 0D 0A 62"})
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

func TestSidebarAndToolWidths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	settings := console.Defaults()
	settings.HideTools = false
	m := New(settings, path, "")
	s, err := headless.Open(m.Config(), nil, headless.Options{})
	if err != nil {
		m.Close()
		t.Fatal(err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			s.Close()
			m.Close()
		}
	})
	drag := func(label string, delta float32) {
		t.Helper()
		hit, err := s.Locate(label)
		if err != nil {
			t.Fatal(err)
		}
		x, y := hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2
		if err = s.Press(x, y); err != nil {
			t.Fatal(err)
		}
		if err = s.Move(x+delta, y); err != nil {
			t.Fatal(err)
		}
		if err = s.Release(x+delta, y); err != nil {
			t.Fatal(err)
		}
	}
	clean := func() {
		t.Helper()
		if err := s.Expect("layout", "clean"); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.lastPanes.workspace - dividerWidth - m.lastPanes.log; got != 264 {
		t.Fatalf("default tools width = %d", got)
	}
	drag("调整左侧栏宽度", 120)
	if m.cfg.SidebarWidth != 360 || m.cfg.ToolWidth != 264 {
		t.Fatalf("after sidebar drag: sidebar %d, tools %d", m.cfg.SidebarWidth, m.cfg.ToolWidth)
	}
	drag("调整工具面板宽度", 120)
	if m.cfg.ToolWidth != 244 || m.cfg.SidebarWidth != 360 {
		t.Fatalf("after tools shrink: sidebar %d, tools %d", m.cfg.SidebarWidth, m.cfg.ToolWidth)
	}
	clean()
	drag("调整左侧栏宽度", -600)
	if m.cfg.SidebarWidth != minSidebarWidth || m.cfg.ToolWidth != minToolWidth {
		t.Fatalf("minimum widths: sidebar %d, tools %d", m.cfg.SidebarWidth, m.cfg.ToolWidth)
	}
	clean()
	drag("调整左侧栏宽度", 360-minSidebarWidth)
	drag("调整工具面板宽度", -140)
	if m.cfg.ToolWidth != 384 {
		t.Fatalf("tools width after widening = %d", m.cfg.ToolWidth)
	}
	drag("调整左侧栏宽度", 500)
	if m.cfg.SidebarWidth != 480 || m.cfg.ToolWidth != 384 {
		t.Fatalf("after sidebar reaches maximum: sidebar %d, tools %d", m.cfg.SidebarWidth, m.cfg.ToolWidth)
	}
	if err := s.Resize(1080, 800); err != nil {
		t.Fatal(err)
	}
	if m.lastPanes.sidebar >= 480 || m.lastPanes.log < minLogWidth || m.cfg.SidebarWidth != 480 || m.cfg.ToolWidth != 384 {
		t.Fatalf("narrow layout lost its preferences: %+v, sidebar %d, tools %d", m.lastPanes, m.cfg.SidebarWidth, m.cfg.ToolWidth)
	}
	clean()
	if err := s.Resize(1500, 800); err != nil {
		t.Fatal(err)
	}
	if m.lastPanes.sidebar != 480 || m.lastPanes.workspace-dividerWidth-m.lastPanes.log != 384 {
		t.Fatalf("widths did not return: %+v", m.lastPanes)
	}
	clean()
	if err := s.Resize(820, 600); err != nil {
		t.Fatal(err)
	}
	if m.lastPanes.workspace < minLogWidth || m.lastPanes.log != 0 || m.cfg.SidebarWidth != 480 {
		t.Fatalf("small window: %+v, preferred sidebar %d", m.lastPanes, m.cfg.SidebarWidth)
	}
	s.Close()
	m.Close()
	closed = true
	saved, err := console.Load(path)
	if err != nil || saved.SidebarWidth != 480 || saved.ToolWidth != 384 {
		t.Fatalf("saved widths: sidebar %d, tools %d, error %v", saved.SidebarWidth, saved.ToolWidth, err)
	}
	reopened := New(saved, "", "")
	defer reopened.Close()
	second, err := headless.Open(reopened.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err = second.Resize(1500, 800); err != nil {
		t.Fatal(err)
	}
	if reopened.lastPanes.sidebar != 480 || reopened.lastPanes.workspace-dividerWidth-reopened.lastPanes.log != 384 {
		t.Fatalf("restored pane widths: %+v", reopened.lastPanes)
	}
}
