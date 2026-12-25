// Package view declares the SCOMM desktop and owns its window state.
package view

import (
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
	"github.com/vivaui/viva/ui/textview"

	"scomm_viva/internal/comm"
	"scomm_viva/internal/console"
)

const (
	Version = "1.0.6"

	windowPadding       = 12
	minimumWindowWidth  = 820
	minimumWindowHeight = 600
	dividerWidth        = 8
	minSidebarWidth     = 224
	maxSidebarWidth     = 480
	minLogWidth         = 410
	minToolWidth        = 244
	maxToolWidth        = 480
)

var (
	channels  = []comm.Channel{comm.Serial, comm.Network}
	protocols = []string{"TCP Client", "TCP Server", "UDP"}
	encodings = []string{"UTF-8", "GBK"}
	formats   = []string{"文本", "HEX"}
	toolNames = []string{"快捷指令", "批量发送", "自动应答", "历史记录", "校验计算", "数据透传"}
)

type streamKey struct {
	comm.Target
	kind string
}

type displayTail struct {
	bytes      []byte
	trailingCR bool
}

var receivedNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

type logLine struct {
	seq  uint64
	text string
	kind string
}

type logSource struct {
	start   int
	lines   []logLine
	longest int
}

func (s *logSource) First() int        { return s.start }
func (s *logSource) Count() int        { return len(s.lines) }
func (s *logSource) Line(n int) string { return s.lines[n-s.start].text }

type captureOptions struct {
	path       string
	chunk, gap string
}

type Model struct {
	cfg                                   console.Settings
	engine                                *console.Engine
	path, notice                          string
	theme                                 ui.Theme
	tree                                  gfx.Tree
	composerIDs                           [2]gfx.ID
	invalidator                           app.Invalidator
	tab, sendChannel, receiveChannel      comm.Channel
	sidebarSplit, toolSplit               ui.SplitterState
	lastPanes                             paneWidths
	tool                                  string
	ports                                 []string
	interfaces                            []string
	peer                                  string
	peers                                 []comm.Target
	netMode                               string
	signal                                string
	states                                [2]comm.State
	busy                                  [2]bool
	counts                                [2]console.Counts
	paused, loop, auto, help, toolsDialog bool
	portList, baudList                    bool
	settingsMenu, fileMenu                bool
	receiveSettings, sendSettings         bool
	receiveFiles, sendFiles               bool
	logView                               *textview.View
	logSource                             logSource
	logRev, lastSeq, retained             uint64
	records                               []console.LogEntry
	displayTails                          map[streamKey]displayTail
	logFilter, logQuery, toolQuery        string
	bridgeDirection                       string
	bridgeActive                          bool
	file                                  captureOptions
	diskPath, diskMode                    string
	picker                                func()
	editOpen                              bool
	editIndex                             int
	editTool, editDelay                   string
	edit                                  console.Rule
	confirmHistory                        bool
	check                                 console.Payload
	dtr, rts                              bool
}

func New(settings console.Settings, path, notice string) *Model {
	for i := range settings.Drafts {
		if settings.Drafts[i].Newline == "" {
			settings.Drafts[i].Newline = "LF"
		}
	}
	settings.Width = max(settings.Width, minimumWindowWidth)
	settings.Height = max(settings.Height, minimumWindowHeight)
	if settings.SidebarWidth <= 0 {
		settings.SidebarWidth = 240
	}
	settings.SidebarWidth = min(maxSidebarWidth, max(minSidebarWidth, settings.SidebarWidth))
	settings.ToolWidth = min(maxToolWidth, max(minToolWidth, settings.ToolWidth))
	m := &Model{cfg: settings, path: path, notice: notice, tab: comm.Serial, sendChannel: comm.Serial, receiveChannel: comm.Serial,
		tool: toolNames[0], logFilter: "全部", bridgeDirection: "双向", logView: &textview.View{},
		diskMode: "时间戳日志", file: captureOptions{chunk: "1024", gap: "0"},
		displayTails: make(map[streamKey]displayTail),
		check:        console.Payload{Format: "HEX", Encoding: "UTF-8", Checksum: "CRC16/MODBUS"}}
	scope := m.tree.Feature("composer")
	m.composerIDs = [2]gfx.ID{m.tree.ID(scope, "serial-data"), m.tree.ID(scope, "network-data")}
	m.applyTheme()
	m.engine = console.NewEngine(m.invalidator.Invalidate)
	m.refreshPorts()
	m.interfaces = []string{""}
	if interfaces, err := net.Interfaces(); err == nil {
		for _, iface := range interfaces {
			if iface.Flags&net.FlagMulticast != 0 {
				m.interfaces = append(m.interfaces, iface.Name)
			}
		}
	}
	return m
}

func (m *Model) applyTheme() {
	m.theme = ui.LightTheme()
	if m.cfg.Dark {
		m.theme = ui.DarkTheme()
	}
	m.theme.Accent = ui.RGB(31, 108, 112)
	m.theme.Primary = ui.RGB(22, 100, 105)
	m.theme.PrimaryForeground = ui.RGB(255, 255, 255)
}

func (m *Model) WindowConfig() app.Config {
	return app.Config{Title: "SCOMM Viva · 串口网络调试助手", Class: "SCOMMViva", Width: m.cfg.Width, Height: m.cfg.Height,
		MinWidth: minimumWindowWidth, MinHeight: minimumWindowHeight, Tree: &m.tree, Invalidator: &m.invalidator, OnWake: m.wake,
		OnResize: func(size gfx.Size) {
			m.cfg.Width = max(minimumWindowWidth, int(size.Width))
			m.cfg.Height = max(minimumWindowHeight, int(size.Height))
		}}
}

type paneWidths struct {
	sidebar, workspace, log int
}

func (m *Model) rememberPaneWidths() {
	// Only changes reported by the dividers replace the saved preferences.
	// A narrower window may temporarily reduce the displayed widths.
	last := m.lastPanes
	if pos := int(math.Round(float64(m.sidebarSplit.Pos))); last.sidebar != 0 && pos != last.sidebar {
		m.cfg.SidebarWidth = pos
	}
	if pos := int(math.Round(float64(m.toolSplit.Pos))); last.log != 0 && pos != last.log {
		m.cfg.ToolWidth = last.workspace - dividerWidth - pos
	}
}

func (m *Model) layoutPanes(showTools bool) paneWidths {
	m.rememberPaneWidths()
	available := m.cfg.Width - 2*windowPadding - dividerWidth
	minWorkspace := workspaceMinimum(showTools)
	sidebarLimit := min(maxSidebarWidth, available-minWorkspace)
	sidebar := max(minSidebarWidth, min(m.cfg.SidebarWidth, sidebarLimit))
	widths := paneWidths{sidebar: sidebar, workspace: available - sidebar}
	m.sidebarSplit.Pos = float32(sidebar)
	if showTools {
		toolsLimit := min(maxToolWidth, widths.workspace-dividerWidth-minLogWidth)
		tools := max(minToolWidth, min(m.cfg.ToolWidth, toolsLimit))
		widths.log = widths.workspace - dividerWidth - tools
		m.toolSplit.Pos = float32(widths.log)
	}
	m.lastPanes = widths
	return widths
}

func workspaceMinimum(showTools bool) int {
	if showTools {
		return minLogWidth + dividerWidth + minToolWidth
	}
	return minLogWidth
}

func (m *Model) PageConfig() ui.PageConfig {
	return ui.PageConfig{View: m.page, Theme: &m.theme, EllipsisTooltips: true}
}

// Config wires the composer into Viva's normalized native text commands.
func (m *Model) Config() app.Config {
	config := desktop.Configure(ui.NewPage(m.PageConfig()), m.WindowConfig())
	original := config.TextInput
	config.TextInput = func(context app.TextInputContext) *app.TextInput {
		input := original(context)
		if input == nil || input.Editor == nil || context.ID != m.composerID() || !m.cfg.EnterSend {
			return input
		}
		wrapped := *input
		editor := input.Editor
		wrapped.Editor = nil
		wrapped.State = app.TextStateOf(editor)
		wrapped.OnEvent = func(event app.TextEvent) (app.TextState, error) {
			if event.Kind == app.TextCommandEvent && event.Command == app.TextInsertNewline && !editor.CompositionActive() {
				if active, _ := m.engine.Progress(m.sendChannel); !active {
					draft := m.cfg.Drafts[m.index()]
					draft.Data = editor.CommittedString()
					m.sendPayload(draft, m.loop)
				}
			} else {
				event.Apply(editor)
			}
			state := app.TextStateOf(editor)
			state.Redraw = true
			return state, nil
		}
		return &wrapped
	}
	return config
}

func (m *Model) composerID() gfx.ID { return m.composerIDs[m.index()] }

func (m *Model) Close() {
	m.rememberPaneWidths()
	m.engine.Close()
	if m.path != "" {
		saved := m.cfg
		for i, p := range saved.Drafts {
			if len(p.Data) > 64<<10 {
				saved.Drafts[i].Data = ""
			}
		}
		if err := console.Save(m.path, saved); err != nil {
			fmt.Println(err)
		}
	}
}

func (m *Model) wake() {
	if next := m.picker; next != nil {
		m.picker = nil
		next()
	}
	for i, channel := range channels {
		m.states[i] = comm.State{Status: "已关闭"}
		m.busy[i] = false
		if s := m.engine.Session(channel); s != nil {
			m.states[i] = s.State()
			select {
			case <-s.Done():
			default:
				m.busy[i] = true
			}
		}
	}
	m.peers = m.states[1].Peers
	slices.SortFunc(m.peers, func(a, b comm.Target) int { return strings.Compare(a.Peer, b.Peer) })
	m.bridgeActive = m.engine.BridgeActive()
	fresh, first, counts := m.engine.Since(m.lastSeq)
	m.counts = counts
	if m.paused {
		return
	}
	if len(fresh) == 0 && first == m.retained {
		return
	}
	m.retained = first
	if len(fresh) > 0 {
		m.lastSeq = fresh[len(fresh)-1].Seq
	}
	expired := 0
	for expired < len(m.records) && m.records[expired].Seq < first {
		expired++
	}
	if expired > 0 {
		shown := 0
		for shown < len(m.logSource.lines) && m.logSource.lines[shown].seq < first {
			shown++
		}
		m.logSource.start += shown
		m.logSource.lines = slices.Delete(m.logSource.lines, 0, shown)
		m.records = slices.Delete(m.records, 0, expired)
	}
	m.records = append(m.records, fresh...)
	for _, rec := range fresh {
		m.appendLog(rec)
	}
	m.logRev++
}

func (m *Model) appendLog(e console.LogEntry) {
	text := e.Message
	if e.Kind == "RX" || e.Kind == "TX" {
		data := e.Data
		if len(data) > 4096 {
			data = data[:4096]
		}
		if m.cfg.Hex {
			text = console.HexText(data)
		} else {
			if e.Datagram {
				text = console.Decode(data, m.cfg.RXEncoding)
			} else {
				key := streamKey{e.Target, e.Kind}
				previous := m.displayTails[key]
				var tail displayTail
				text, tail.bytes = console.DecodeChunk(data, previous.bytes, m.cfg.RXEncoding)
				tail.trailingCR = e.Kind == "RX" && strings.HasSuffix(text, "\r") && len(tail.bytes) == 0
				if (len(tail.bytes) == 0 && !tail.trailingCR) || len(data) < len(e.Data) {
					delete(m.displayTails, key)
				} else {
					if len(m.displayTails) >= 1024 {
						clear(m.displayTails)
					}
					m.displayTails[key] = tail
				}
				// CR was already displayed as a line ending in the previous frame.
				if stripped, splitCRLF := strings.CutPrefix(text, "\n"); previous.trailingCR && splitCRLF {
					text = stripped
					if len(e.Data) == 1 {
						return
					}
				}
			}
			text = strings.ReplaceAll(text, "\x00", "␀")
			if e.Kind == "RX" {
				text = receivedNewlines.Replace(text)
			} else {
				text = strings.ReplaceAll(text, "\r\n", " ↵ ")
				text = strings.ReplaceAll(text, "\r", " ␍ ")
				text = strings.ReplaceAll(text, "\n", " ↵ ")
			}
			text = strings.ReplaceAll(text, "\t", "    ")
		}
		if len(data) < len(e.Data) {
			text += fmt.Sprintf(" … [%d B]", len(e.Data))
		}
	}
	// The next record already starts on a new row. Keep any preceding blank lines.
	text = strings.TrimSuffix(text, "\n")
	if m.cfg.Timestamp {
		prefix := fmt.Sprintf("%s  %-4s  %s", e.At.Format("15:04:05.000"), e.Kind, e.Channel)
		if e.Peer != "" {
			prefix += " · " + e.Peer
		}
		if e.Origin != "" {
			prefix += " · " + e.Origin
		}
		text = prefix + "   " + text
	}
	if m.cfg.HideRX && e.Kind == "RX" {
		return
	}
	if m.logFilter != "全部" && string(e.Channel) != m.logFilter {
		return
	}
	if m.logQuery != "" && !strings.Contains(strings.ToLower(text), strings.ToLower(m.logQuery)) {
		return
	}
	for row := range strings.SplitSeq(text, "\n") {
		m.logSource.lines = append(m.logSource.lines, logLine{e.Seq, row, e.Kind})
		m.logSource.longest = max(m.logSource.longest, len(row))
	}
}

func (m *Model) rebuild() {
	m.logSource.start, m.logSource.longest = 0, 0
	m.logView.Selection = textview.Selection{}
	clear(m.displayTails)
	clear(m.logSource.lines)
	m.logSource.lines = m.logSource.lines[:0]
	for _, rec := range m.records {
		m.appendLog(rec)
	}
	m.logRev++
}

func (m *Model) refreshPorts() {
	ports, err := comm.SerialPorts()
	if err != nil {
		m.setError(err)
	}
	m.ports = ports
}

func (m *Model) setError(err error) {
	if err != nil {
		m.notice = err.Error()
	}
}
func label(v string) string { return v }
func (m *Model) index() int {
	if m.sendChannel == comm.Network {
		return 1
	}
	return 0
}
func (m *Model) requestPicker(fn func()) { m.picker = fn; m.invalidator.Invalidate() }

func (m *Model) framing() (comm.Framing, error) {
	maxSize, err := number(m.cfg.FrameMax, 1, 65536, "最大包长")
	if err != nil {
		return comm.Framing{}, err
	}
	idle, err := number(m.cfg.FrameIdle, 0, 60000, "分包空闲时间")
	if err != nil {
		return comm.Framing{}, err
	}
	end, err := console.Hex(m.cfg.FrameEnd)
	if err != nil || len(end) > maxSize {
		return comm.Framing{}, fmt.Errorf("分包结束符必须是有效 HEX 且不超过最大包长")
	}
	return comm.Framing{Max: maxSize, Idle: time.Duration(idle) * time.Millisecond, End: end}, nil
}

func number(value string, low, high int, name string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("%s须在 %d 至 %d 之间", name, low, high)
	}
	return n, nil
}

func (m *Model) open(channel comm.Channel) {
	idx := 0
	if channel == comm.Network {
		idx = 1
	}
	if m.busy[idx] {
		m.engine.Cancel(channel)
		m.engine.Session(channel).Stop()
		m.states[idx].Status = "正在关闭"
		return
	}
	f, err := m.framing()
	if err != nil {
		m.setError(err)
		return
	}
	m.notice = ""
	if idx == 0 {
		if strings.TrimSpace(m.cfg.Serial.Path) == "" {
			m.notice = "请选择或输入串口路径"
			return
		}
		m.cfg.Serial.Path = strings.TrimSpace(m.cfg.Serial.Path)
		m.cfg.Serial.Baud = strings.TrimSpace(m.cfg.Serial.Baud)
		m.engine.OpenSerial(m.cfg.Serial, f)
		m.dtr, m.rts = m.cfg.Serial.DTR, m.cfg.Serial.RTS
	} else {
		m.netMode = m.cfg.Network.Mode
		m.peer = ""
		m.engine.OpenNetwork(m.cfg.Network, f)
	}
	m.busy[idx] = true
	m.states[idx].Status = "正在打开"
}

func (m *Model) destination() (console.Destination, error) {
	key := ""
	if m.sendChannel == comm.Network {
		key = m.peer
		if m.netMode == "UDP" {
			key = m.cfg.Network.Remote
		}
	}
	return m.engine.Destination(m.sendChannel, key)
}

func (m *Model) sendPayload(p console.Payload, loop bool) {
	b, err := p.Bytes()
	if err != nil {
		m.setError(err)
		return
	}
	if len(b) == 0 {
		m.notice = "请输入要发送的数据"
		return
	}
	d, err := m.destination()
	if err != nil {
		m.setError(err)
		return
	}
	count, interval := 1, 0
	if loop {
		interval, err = number(m.cfg.LoopMS, 1, 3600000, "循环间隔")
		if err != nil {
			m.setError(err)
			return
		}
		count = 0
	}
	err = m.engine.Sequence(d, []console.SendTask{{Bytes: b}}, count, time.Duration(interval)*time.Millisecond, "手动")
	if err != nil {
		m.setError(err)
		return
	}
	if len(p.Data) <= 8192 {
		m.cfg.History = append(m.cfg.History, console.History{At: time.Now(), Channel: m.sendChannel, Payload: p})
		if n := len(m.cfg.History) - 200; n > 0 {
			m.cfg.History = slices.Delete(m.cfg.History, 0, n)
		}
	}
	m.notice = ""
}

func (m *Model) sendDraft() { m.sendPayload(m.cfg.Drafts[m.index()], m.loop) }

func (m *Model) selectChannel(channel comm.Channel) {
	m.tab, m.sendChannel = channel, channel
	m.invalidator.Invalidate()
}

func convertDraftFormat(p *console.Payload, wasHex bool) error {
	if wasHex {
		b, err := console.Hex(p.Data)
		if err != nil {
			return fmt.Errorf("无法转换为 ASCII: %w", err)
		}
		p.Data = console.NormalizeNewlines(console.Decode(b, p.Encoding), p.Newline)
		return nil
	}
	content := *p
	content.Format, content.Suffix, content.Checksum, content.AT = "文本", "无", "无", false
	b, err := content.Bytes()
	if err != nil {
		return fmt.Errorf("无法转换为 HEX: %w", err)
	}
	p.Data = console.HexText(b)
	return nil
}
