package view

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/textview"

	"scomm_viva/internal/comm"
)

func (m *Model) page() {
	wide := m.cfg.Width >= 1080
	ui.Column().Fill().Pad(windowPadding).Gap(8).Children(func() {
		ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text("SCOMM").FontSize(24).Bold()
			ui.Text("串口网络调试助手").Muted().Grow(1)
			files := ui.Button("文件")
			if files.Clicked() {
				m.fileMenu = !m.fileMenu
			}
			ui.Menu(files, &m.fileMenu, func(menu *ui.MenuItems) {
				if menu.Item("接收文件和日志").Clicked() {
					m.receiveChannel = m.tab
					m.receiveFiles = true
				}
				if menu.Item("从文件发送").Clicked() {
					m.sendFiles = true
				}
			})
			settings := ui.Button("设置")
			if settings.Clicked() {
				m.settingsMenu = !m.settingsMenu
			}
			ui.Menu(settings, &m.settingsMenu, func(menu *ui.MenuItems) {
				if menu.Item("接收设置").Clicked() {
					m.receiveSettings = true
				}
				if menu.Item("发送设置").Clicked() {
					m.sendSettings = true
				}
			})
			if ui.Button("工具").Clicked() {
				if wide {
					m.cfg.HideTools = !m.cfg.HideTools
				} else {
					m.toolsDialog = true
				}
			}
			theme := "深色"
			if m.cfg.Dark {
				theme = "浅色"
			}
			if ui.Button(theme).Clicked() {
				m.cfg.Dark = !m.cfg.Dark
				m.applyTheme()
			}
			if ui.Button("帮助").Clicked() {
				m.help = true
			}
		})
		showTools := wide && !m.cfg.HideTools
		panes := m.layoutPanes(showTools)
		ui.Row().Grow(1).FillWidth().Children(func() {
			m.sidebar(float32(panes.sidebar))
			ui.Splitter(&m.sidebarSplit).Mins(minSidebarWidth, float32(workspaceMinimum(showTools))).
				Maxs(maxSidebarWidth, 0).SplitterThickness(dividerWidth).Label("调整左侧栏宽度")
			ui.Column().Grow(1).FillHeight().Gap(8).Children(func() {
				ui.Row().Grow(1).FillWidth().Children(func() {
					if showTools {
						m.logPanel(ui.Column().Width(float32(panes.log)).FillHeight())
						ui.Splitter(&m.toolSplit).Mins(minLogWidth, minToolWidth).
							Maxs(0, maxToolWidth).SplitterThickness(dividerWidth).Label("调整工具面板宽度")
						ui.Column().Grow(1).FillHeight().PadLeft(4).Children(m.toolbox)
					} else {
						m.logPanel(ui.Column().Grow(1).FillHeight())
					}
				})
				m.composer()
			})
		})
		m.status()
	})
	m.dialogs()
	if !m.editOpen && !m.receiveSettings && !m.sendSettings && !m.receiveFiles && !m.sendFiles && !m.help && !m.toolsDialog && !m.confirmHistory {
		m.shortcuts()
	}
}

func (m *Model) card(box ui.Box) ui.Box {
	return box.Background(m.theme.Card).Border(1, m.theme.Border).Radius(8)
}

func (m *Model) sidebar(width float32) {
	m.card(ui.Column()).Width(width).FillHeight().Pad(8).Gap(6).Children(func() {
		previousTab := m.tab
		ui.Tabs(&m.tab, channels, func(c comm.Channel) string { return string(c) + "设置" })
		if m.tab != previousTab {
			m.selectChannel(m.tab)
		}
		ui.Scroll().Grow(1).FillWidth().Scrollbars().Children(func() {
			ui.Column().FillWidth().Gap(4).Children(func() {
				if m.tab == comm.Serial {
					m.serialPanel()
				} else {
					m.networkPanel()
				}
				m.card(ui.Column()).FillWidth().Pad(6).Gap(4).Children(func() {
					ui.Text("接收设置").Bold()
					m.receiveControls()
					if ui.Button("接收保存…").Height(28).Clicked() {
						m.receiveChannel = m.tab
						m.receiveFiles = true
					}
				})
				m.card(ui.Column()).FillWidth().Pad(6).Gap(4).Children(func() {
					ui.Text("发送设置").Bold()
					m.sendControls()
				})
			})
		})
	})
}

func (m *Model) receiveControls() {
	wasHex, wasTimestamp, wasEncoding, wasHidden := m.cfg.Hex, m.cfg.Timestamp, m.cfg.RXEncoding, m.cfg.HideRX
	mode := "文本"
	if m.cfg.Hex {
		mode = "HEX"
	}
	ui.Row().FillWidth().Gap(4).Items(ui.Center).Children(func() {
		ui.Choice(&mode, formats, formatLabel).Grow(1)
		if ui.Button("分包…").Clicked() {
			m.receiveSettings = true
		}
	})
	m.cfg.Hex = mode == "HEX"
	ui.Row().FillWidth().Gap(4).Children(func() {
		ui.Checkbox(&m.cfg.Timestamp, "日志模式")
		ui.Checkbox(&m.cfg.Wrap, "按宽度换行")
	})
	ui.Row().FillWidth().Gap(4).Items(ui.Center).Children(func() {
		ui.Checkbox(&m.cfg.Follow, "自动滚屏")
		if !m.cfg.Hex {
			ui.Select(&m.cfg.RXEncoding, encodings, label).Label("接收编码").Grow(1)
		}
	})
	ui.Checkbox(&m.cfg.HideRX, "接收数据不显示")
	if wasHex != m.cfg.Hex || wasTimestamp != m.cfg.Timestamp || wasEncoding != m.cfg.RXEncoding || wasHidden != m.cfg.HideRX {
		m.rebuild()
	}
}

func (m *Model) sendControls() {
	p := &m.cfg.Drafts[m.index()]
	before := p.Format
	wasHex := before == "HEX"
	ui.Row().FillWidth().Gap(4).Items(ui.Center).Children(func() {
		ui.Choice(&p.Format, formats, formatLabel).Grow(1)
		if ui.Button("附加位…").PadSides(6, 10, 6, 10).Clicked() {
			m.sendSettings = true
		}
	})
	if (p.Format == "HEX") != wasHex {
		if err := convertDraftFormat(p, wasHex); err != nil {
			p.Format = before
			m.setError(err)
		} else {
			m.invalidator.Invalidate()
		}
	}
	ui.Row().FillWidth().Gap(4).Items(ui.Center).Children(func() {
		ui.Checkbox(&p.Escapes, "解析转义")
		if p.Format != "HEX" {
			ui.Select(&p.Encoding, encodings, label).Label("发送编码").Grow(1)
		}
	})
	if p.Format != "HEX" {
		ui.Select(&p.Newline, []string{"LF", "CR", "CRLF"}, label).Label("内容换行").FillWidth()
	}
	ui.Row().FillWidth().Gap(4).Items(ui.Center).Children(func() {
		ui.Checkbox(&m.loop, "循环发送")
		ui.TextField(&m.cfg.LoopMS, "循环间隔（毫秒）", "1000").Grow(1).ReadOnly(!m.loop)
		ui.Text("ms").Muted()
	})
	if ui.Button("从文件发送…").Height(28).Clicked() {
		m.sendFiles = true
	}
	ui.Row().FillWidth().Gap(4).Children(func() {
		for _, name := range []string{"快捷指令", "历史记录"} {
			ui.Key(name)
			if ui.Button(name).Height(28).Clicked() {
				m.tool = name
				if m.cfg.Width >= 1080 {
					m.cfg.HideTools = false
				} else {
					m.toolsDialog = true
				}
			}
		}
	})
}

func formatLabel(format string) string {
	if format == "文本" {
		return "ASCII"
	}
	return format
}

var baudRates = []string{"300", "600", "1200", "2400", "4800", "9600", "14400", "19200", "28800", "38400", "57600", "74880", "115200", "230400", "460800", "500000", "921600", "1000000", "1500000", "2000000", "3000000"}

var dropdownArrow = gfx.Icon{ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
	Commands: []gfx.PathCommand{gfx.MoveTo(6, 9), gfx.LineTo(12, 15), gfx.LineTo(18, 9)}}

func inputDropdown(value *string, name, placeholder string, options []string, open *bool, locked bool) ui.Box {
	field := ui.TextField(value, name, placeholder).ReadOnly(locked).Height(26).Grow(1)
	if locked {
		return field
	}
	field.Action(dropdownArrow, name+"列表")
	clicked := field.ActionClicked()
	shortcut := field.Shortcut(ui.Alt, "down")
	if clicked || shortcut {
		*open = !*open
	}
	ui.Popover(field, open, ui.PopoverSpec{Align: ui.Start, MatchAnchorWidth: true, Padding: 4, KeepOpenOnAnchor: true, Instant: true}, func() {
		if len(options) == 0 {
			ui.Text("未检测到设备").Muted()
			return
		}
		ui.Scroll().FillWidth().Height(float32(min(8, len(options)) * 29)).Scrollbars().Children(func() {
			ui.Column().FillWidth().Gap(1).Children(func() {
				for _, option := range options {
					ui.Key(option)
					item := ui.Button(option).FillWidth().Height(28).PadSides(0, 8, 0, 8)
					color := ui.PageTheme().Foreground
					if *value == option {
						item.Primary()
						color = ui.PageTheme().PrimaryForeground
					}
					item.Children(func() {
						ui.Row().Fill().Items(ui.Center).Children(func() {
							ui.Text(option).Grow(1).Ellipsis().Color(color).FontSize(13)
						})
					})
					if item.Clicked() {
						*value = option
						*open = false
					}
				}
			})
		})
	})
	return field
}

func parameterRow(name string, body func()) {
	ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
		ui.Text(name).Width(58).Muted().Ellipsis()
		body()
	})
}

func paramSelect(name string, choice *string, choices []string, locked bool) {
	parameterRow(name, func() {
		ui.Select(choice, choices, label).Label(name).Height(26).Grow(1).Disabled(locked)
	})
}

func field(name string, value *string, placeholder string) {
	ui.Column().FillWidth().Gap(3).Children(func() {
		ui.Text(name).Muted()
		ui.TextField(value, name, placeholder).FillWidth()
	})
}

func pick(name string, value *string, options []string) {
	ui.Column().FillWidth().Gap(3).Children(func() {
		ui.Text(name).Muted()
		ui.Select(value, options, label).Label(name).FillWidth()
	})
}

func (m *Model) serialPanel() {
	c := &m.cfg.Serial
	locked := m.busy[0]
	parameterRow("串口号", func() {
		inputDropdown(&c.Path, "串口号", "选择或输入", m.ports, &m.portList, locked)
	})
	parameterRow("波特率", func() {
		inputDropdown(&c.Baud, "波特率", "115200", baudRates, &m.baudList, locked)
	})
	paramSelect("数据位", &c.Bits, []string{"5", "6", "7", "8"}, locked)
	paramSelect("停止位", &c.Stop, []string{"1", "1.5", "2"}, locked)
	paramSelect("校验位", &c.Parity, []string{"NONE", "ODD", "EVEN", "MARK", "SPACE"}, locked)
	flow := []string{"NONE", "RTS/CTS", "XON/XOFF"}
	if runtime.GOOS == "windows" {
		flow = append(flow, "DTR/DSR")
	}
	paramSelect("流控制", &c.Flow, flow, locked)
	caption := "打开串口"
	if locked {
		caption = "关闭串口"
	}
	ui.Row().FillWidth().Gap(6).Children(func() {
		if ui.Button("刷新设备").Height(28).Disabled(locked).Clicked() {
			m.refreshPorts()
		}
		if ui.Button(caption).Primary().Height(28).Grow(1).Clicked() {
			m.portList, m.baudList = false, false
			m.signal = ""
			m.open(comm.Serial)
		}
	})
}

func (m *Model) serialSignals() {
	ui.Row().FillWidth().Gap(6).Children(func() {
		dtr, rts := m.dtr, m.rts
		ui.Checkbox(&m.dtr, "DTR")
		ui.Checkbox(&m.rts, "RTS")
		s := m.engine.Session(comm.Serial)
		if s == nil {
			return
		}
		if dtr != m.dtr {
			if err := s.SetSignal("DTR", m.dtr); err != nil {
				m.setError(err)
				m.dtr = dtr
			} else {
				m.cfg.Serial.DTR = m.dtr
			}
		}
		if rts != m.rts {
			if err := s.SetSignal("RTS", m.rts); err != nil {
				m.setError(err)
				m.rts = rts
			} else {
				m.cfg.Serial.RTS = m.rts
			}
		}
		if ui.Button("状态").Clicked() {
			status, err := s.Signals()
			if err != nil {
				m.setError(err)
			} else {
				m.signal = fmt.Sprintf("CTS %t · DSR %t\nDCD %t · RI %t", status.CTS, status.DSR, status.DCD, status.RI)
			}
		}
	})
	if m.signal != "" {
		ui.Wrap(m.signal).FillWidth().Muted()
	}
}

func (m *Model) networkPanel() {
	c := &m.cfg.Network
	if !m.busy[1] {
		pick("网络模式", &c.Mode, protocols)
		pick("地址族", &c.Family, []string{"IPv4", "IPv6", "自动"})
		field("本地地址", &c.Local, "127.0.0.1:8080")
		switch c.Mode {
		case "TCP Client":
			field("远端地址", &c.Remote, "example.com:8080")
			ui.Checkbox(&c.Reconnect, "断开后重连")
		case "TCP Server":
			pick("接入策略", &c.Filter, []string{"关闭", "黑名单", "白名单"})
			if c.Filter != "关闭" {
				field("IP / CIDR 列表", &c.Addresses, "用逗号分隔")
			}
		case "UDP":
			if c.Family != "IPv6" {
				ui.Checkbox(&c.Broadcast, "允许广播")
			}
			field("组播地址", &c.Group, "可留空")
			ui.Select(&c.Interface, m.interfaces, func(name string) string {
				if name == "" {
					return "系统默认网卡"
				}
				return name
			}).Label("组播网卡").FillWidth()
		}
	} else {
		ui.Text(m.netMode).Bold()
		ui.Text(m.states[1].Local).Ellipsis().FillWidth()
	}
	mode := c.Mode
	if m.busy[1] {
		mode = m.netMode
	}
	if mode == "UDP" {
		field("UDP 发送目标", &c.Remote, "127.0.0.1:8080")
	}
	if mode == "TCP Server" && m.busy[1] {
		peers := []string{"", comm.AllPeers}
		for _, p := range m.peers {
			peers = append(peers, p.Peer)
		}
		ui.Select(&m.peer, peers, func(s string) string {
			switch s {
			case "":
				return "选择 TCP 客户端"
			case comm.AllPeers:
				return "所有客户端"
			}
			return s
		}).Label("TCP 发送目标").FillWidth()
		if ui.Button("断开选中客户端").Disabled(m.peer == "" || m.peer == comm.AllPeers).Clicked() {
			for _, peer := range m.peers {
				if peer.Peer == m.peer {
					m.engine.Session(comm.Network).Disconnect(peer)
					m.peer = ""
					break
				}
			}
		}
	}
	caption := "打开网络"
	if m.busy[1] {
		caption = "关闭网络"
	}
	if ui.Button(caption).Primary().FillWidth().Clicked() {
		m.open(comm.Network)
	}
}

func (m *Model) logPanel(panel ui.Box) {
	m.card(panel).Pad(10).Gap(6).Children(func() {
		ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Text("数据日志").Bold()
			previousQuery, previousFilter := m.logQuery, m.logFilter
			ui.Select(&m.logFilter, []string{"全部", "串口", "网络"}, label).Label("日志通道").Width(90)
			ui.TextField(&m.logQuery, "搜索日志", "搜索日志").Grow(1)
			if previousQuery != m.logQuery || previousFilter != m.logFilter {
				m.rebuild()
			}
			caption := "暂停"
			if m.paused {
				caption = "继续"
			}
			if ui.Button(caption).Clicked() {
				m.paused = !m.paused
				if !m.paused {
					m.invalidator.Invalidate()
				}
			}
			if ui.Button("清空日志").Clicked() {
				m.engine.Clear()
				m.records = nil
				m.rebuild()
			}
		})
		if len(m.logSource.lines) == 0 {
			ui.Column().Grow(1).FillWidth().Center().Gap(4).Children(func() {
				ui.Text("暂无通信数据").Muted()
			})
		} else {
			m.logView.Declare(textview.Spec{Label: "数据日志", Source: &m.logSource, Revision: m.logRev, Scroll: true, Follow: m.cfg.Follow, Wrap: m.cfg.Wrap,
				Font: gfx.TextStyle{Size: 13, Color: m.theme.Foreground, Mono: true}, PadX: 4, PadY: 6, LineHeight: 20,
				Selection: m.theme.Selection, Spans: m.logSpan, ContentWidth: float32(m.logSource.longest*8 + 20)}).Grow(1).FillWidth()
		}
	})
}

func (m *Model) logSpan(n int, text string, dst []textview.Span) []textview.Span {
	color := m.theme.Foreground
	switch m.logSource.lines[n-m.logSource.start].kind {
	case "TX":
		color = m.theme.InfoColor()
	case "ERR":
		color = m.theme.Danger
	case "INFO":
		color = m.theme.MutedForeground
	}
	return append(dst, textview.Span{From: 0, To: len(text), Color: color})
}

func (m *Model) composer() {
	m.card(ui.Column()).FillWidth().Pad(10).Gap(6).Children(func() {
		ui.Row().FillWidth().Items(ui.Center).Gap(6).Children(func() {
			previous := m.sendChannel
			ui.Tabs(&m.sendChannel, channels, func(c comm.Channel) string { return string(c) + "发送" })
			if previous != m.sendChannel {
				m.selectChannel(m.sendChannel)
			}
			if m.sendChannel == comm.Network {
				target := m.peer
				switch {
				case m.netMode == "UDP":
					target = m.cfg.Network.Remote
				case m.netMode == "TCP Client":
					target = m.cfg.Network.Remote
				case target == comm.AllPeers:
					target = "所有客户端"
				case target == "" && m.netMode == "TCP Server":
					target = "未选客户端"
				}
				ui.Text(target).Grow(1).Ellipsis().Muted()
			} else {
				ui.Spacer().Grow(1)
			}
			if ui.Button("清空发送").Clicked() {
				m.cfg.Drafts[m.index()].Data = ""
			}
		})
		if m.sendChannel == comm.Serial && m.busy[0] {
			m.serialSignals()
		}
		p := &m.cfg.Drafts[m.index()]
		active, progress := m.engine.Progress(m.sendChannel)
		ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
			editor := ui.TextArea(&p.Data, "发送内容", "输入发送数据", ui.WithID(m.composerID())).Height(70).Grow(1)
			ctrl := editor.Shortcut(ui.Ctrl, "enter")
			primary := false
			if runtime.GOOS == "darwin" {
				primary = editor.Shortcut(ui.Primary, "enter")
			}
			if !active && (ctrl || primary) {
				m.sendDraft()
			}
			if active {
				if ui.Button("停止发送").Clicked() {
					m.engine.Cancel(m.sendChannel)
				}
			} else if ui.Button("发送").Primary().Clicked() {
				m.sendDraft()
			}
		})
		if progress != "" {
			ui.Text(progress).Muted().FillWidth().Ellipsis()
		}
	})
}

func (m *Model) status() {
	ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
		ui.Text(statusText("串口", m.states[0].Status)).Muted()
		ui.Text(statusText("网络", m.states[1].Status)).Muted()
		ui.Spacer().Grow(1)
		if m.notice != "" {
			ui.Text(m.notice).Grow(3).Ellipsis().Color(m.theme.Danger)
		}
		rx := m.counts[0].RX + m.counts[1].RX
		tx := m.counts[0].TX + m.counts[1].TX
		ui.Textf("RX %d B", rx).Muted()
		ui.Textf("TX %d B", tx).Muted()
		if ui.Button("重置计数").Clicked() {
			m.engine.ResetCounts()
			m.invalidator.Invalidate()
		}
	})
}

func statusText(name, status string) string {
	if strings.TrimSpace(status) == "" {
		status = "已关闭"
	}
	return name + " · " + status
}

func (m *Model) shortcuts() {
	for _, cmd := range m.cfg.Quick {
		if !cmd.Enabled {
			continue
		}
		mod, key, ok := parseShortcut(cmd.Shortcut)
		if ok && ui.Shortcut(mod, key) {
			m.sendPayload(cmd.Payload, false)
		}
	}
}
