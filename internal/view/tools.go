package view

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"scomm_viva/internal/comm"
	"scomm_viva/internal/console"
)

func (m *Model) toolbox() {
	m.card(ui.Column()).Fill().Pad(10).Gap(8).Children(func() {
		for start := 0; start < len(toolNames); start += 3 {
			ui.Row().FillWidth().Gap(4).Children(func() {
				for _, name := range toolNames[start:min(start+3, len(toolNames))] {
					ui.Key(name)
					entry := ui.Button(name).PadSides(4, 6, 4, 6).FontSize(12).Grow(1)
					if m.tool == name {
						entry.Primary()
					}
					if entry.Clicked() {
						m.tool = name
					}
				}
			})
		}
		switch m.tool {
		case "快捷指令", "批量发送", "自动应答":
			m.commandTools()
		case "历史记录":
			m.history()
		case "校验计算":
			m.calculator()
		case "数据透传":
			m.bridge()
		}
	})
}

func (m *Model) rows(tool string) []console.Rule {
	if tool == "自动应答" {
		return slices.Clone(m.cfg.Rules)
	}
	list := m.cfg.Quick
	if tool == "批量发送" {
		list = m.cfg.Batch
	}
	rows := make([]console.Rule, len(list))
	for i, c := range list {
		rows[i].Command = c
	}
	return rows
}

func (m *Model) setRows(tool string, rows []console.Rule) bool {
	switch tool {
	case "自动应答":
		if err := console.ValidateRules(rows); err != nil {
			m.setError(err)
			return false
		}
		if m.auto {
			if err := m.engine.SetRules(rows); err != nil {
				m.setError(err)
				return false
			}
		}
		m.cfg.Rules = rows
	case "快捷指令", "批量发送":
		if tool == "快捷指令" {
			seen := map[string]bool{}
			for _, r := range rows {
				if r.Shortcut == "" {
					continue
				}
				mod, key, ok := parseShortcut(r.Shortcut)
				chord := fmt.Sprintf("%d:%s", mod, key)
				if !ok || seen[chord] {
					m.notice = "快捷键无效或重复"
					return false
				}
				seen[chord] = true
			}
		}
		commands := make([]console.Command, len(rows))
		for i, r := range rows {
			commands[i] = r.Command
		}
		if tool == "快捷指令" {
			m.cfg.Quick = commands
		} else {
			m.cfg.Batch = commands
		}
	}
	m.notice = ""
	return true
}

func (m *Model) commandTools() {
	tool := m.tool
	rows := m.rows(tool)
	ui.Row().FillWidth().Gap(5).Items(ui.Center).Children(func() {
		if ui.Button("新建").Clicked() {
			m.openEditor(tool, -1, console.Rule{
				Command: console.Command{Enabled: true, Payload: console.Payload{Format: "文本", Encoding: "UTF-8", Newline: "LF", Checksum: "无", Suffix: "无"}}, MatchMode: "文本"})
		}
		if ui.Button("导入 CSV").Clicked() {
			m.importRows(tool)
		}
		if ui.Button("导出").Clicked() {
			m.exportRows(tool, rows)
		}
	})
	ui.TextField(&m.toolQuery, "筛选工具记录", "名称或内容").FillWidth()
	if tool == "自动应答" {
		before := m.auto
		ui.Checkbox(&m.auto, "启用自动应答")
		if before != m.auto {
			apply := rows
			if !m.auto {
				apply = nil
			}
			if err := m.engine.SetRules(apply); err != nil {
				m.setError(err)
				m.auto = false
			}
		}
	}
	if tool == "批量发送" {
		active, _ := m.engine.Progress(m.sendChannel)
		ui.Row().FillWidth().Items(ui.Center).Gap(6).Children(func() {
			ui.TextField(&m.cfg.Repeat, "批量循环次数", "1").Grow(1)
			if active {
				if ui.Button("停止").Clicked() {
					m.engine.Cancel(m.sendChannel)
				}
			} else if ui.Button("运行批量").Primary().Clicked() {
				m.runBatch()
			}
		})
	}
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().FillWidth().Gap(4).Children(func() {
			if len(rows) == 0 {
				ui.Text("暂无记录").Muted()
			}
			for i, r := range rows {
				if !contains(m.toolQuery, r.Name, r.Data, r.Match) {
					continue
				}
				ui.KeyInt(i)
				m.commandRow(tool, rows, i, r)
			}
		})
	})
}

func (m *Model) commandRow(tool string, rows []console.Rule, i int, r console.Rule) {
	ui.Column().FillWidth().Pad(4).Gap(3).Children(func() {
		ui.Row().FillWidth().Items(ui.Center).Gap(3).Children(func() {
			enabled := r.Enabled
			ui.Checkbox(&enabled, fmt.Sprintf("启用 %s", r.Name)).Grow(1)
			if enabled != r.Enabled {
				rows[i].Enabled = enabled
				m.setRows(tool, rows)
			}
			if tool == "快捷指令" && ui.Button("发送指令").Disabled(!r.Enabled).Clicked() {
				m.sendPayload(r.Payload, false)
			}
			if ui.Button("编辑").Clicked() {
				m.openEditor(tool, i, r)
			}
		})
		text := r.Data
		if tool == "自动应答" {
			text = r.Match + " → " + text
		}
		if tool == "批量发送" {
			text = fmt.Sprintf("%d ms · %s", r.DelayMS, text)
		}
		if r.Shortcut != "" {
			text = r.Shortcut + " · " + text
		}
		ui.Text(strings.ReplaceAll(text, "\n", " ↵ ")).FillWidth().Ellipsis().Muted()
		ui.Row().Gap(4).Children(func() {
			if ui.Button("上移").Disabled(i == 0).Clicked() {
				rows[i-1], rows[i] = rows[i], rows[i-1]
				m.setRows(tool, rows)
			}
			if ui.Button("下移").Disabled(i >= len(rows)-1).Clicked() {
				rows[i+1], rows[i] = rows[i], rows[i+1]
				m.setRows(tool, rows)
			}
			if ui.Button("删除").Clicked() {
				m.setRows(tool, slices.Delete(slices.Clone(rows), i, i+1))
			}
		})
		ui.Divider()
	})
}

func (m *Model) runBatch() {
	count, err := number(m.cfg.Repeat, 1, 100000, "循环次数")
	if err != nil {
		m.setError(err)
		return
	}
	d, err := m.destination()
	if err != nil {
		m.setError(err)
		return
	}
	var tasks []console.SendTask
	for _, cmd := range m.cfg.Batch {
		if !cmd.Enabled {
			continue
		}
		data, err := cmd.Bytes()
		if err != nil {
			m.setError(err)
			return
		}
		tasks = append(tasks, console.SendTask{Bytes: data, Delay: time.Duration(cmd.DelayMS) * time.Millisecond})
	}
	m.setError(m.engine.Sequence(d, tasks, count, 0, "批量"))
}

func (m *Model) openEditor(tool string, index int, row console.Rule) {
	if row.Payload.Newline == "" {
		row.Payload.Newline = "LF"
	}
	m.editOpen, m.editTool, m.editIndex, m.edit, m.editDelay = true, tool, index, row, strconv.Itoa(row.DelayMS)
}

func (m *Model) saveEditor() {
	r := m.edit
	if strings.TrimSpace(r.Name) == "" {
		m.notice = "请输入指令名称"
		return
	}
	if err := console.ValidatePayload(r.Payload); err != nil {
		m.setError(err)
		return
	}
	delay, err := number(m.editDelay, 0, 600000, "发送前延迟")
	if err != nil {
		m.setError(err)
		return
	}
	r.DelayMS = delay
	rows := m.rows(m.editTool)
	if m.editIndex < 0 {
		if len(rows) >= 1000 {
			m.notice = "最多保存 1000 条记录"
			return
		}
		rows = append(rows, r)
	} else if m.editIndex < len(rows) {
		rows[m.editIndex] = r
	} else {
		return
	}
	if m.setRows(m.editTool, rows) {
		m.editOpen = false
	}
}

func (m *Model) history() {
	ui.Row().FillWidth().Gap(4).Children(func() {
		ui.TextField(&m.toolQuery, "搜索历史记录", "搜索记录").Grow(1)
		if ui.Button("清空").Clicked() {
			m.confirmHistory = true
		}
	})
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().FillWidth().Gap(4).Children(func() {
			if len(m.cfg.History) == 0 {
				ui.Text("暂无发送记录").Muted()
			}
			for i := len(m.cfg.History) - 1; i >= 0; i-- {
				rec := m.cfg.History[i]
				if !contains(m.toolQuery, rec.Payload.Data, string(rec.Channel)) {
					continue
				}
				ui.KeyInt(i)
				ui.Row().FillWidth().Gap(4).Items(ui.Center).Children(func() {
					ui.Textf("%s · %s", rec.At.Format("15:04:05"), rec.Channel).Muted().Grow(1).Ellipsis()
					if ui.Button("填入").Clicked() {
						m.selectChannel(rec.Channel)
						m.cfg.Drafts[m.index()] = rec.Payload
					}
					if ui.Button("重发").Clicked() {
						m.selectChannel(rec.Channel)
						m.sendPayload(rec.Payload, false)
					}
				})
				ui.Text(strings.ReplaceAll(rec.Payload.Data, "\n", " ↵ ")).FillWidth().Ellipsis().Muted()
				ui.Divider()
			}
		})
	})
}

func (m *Model) calculator() {
	p := &m.check
	pick("输入格式", &p.Format, formats)
	if p.Format == "文本" {
		pick("字符编码", &p.Encoding, encodings)
	}
	pick("校验算法", &p.Checksum, console.Algorithms)
	if p.Checksum == "固定字节" {
		field("附加 HEX", &p.Fixed, "AA BB")
	}
	ui.TextArea(&p.Data, "校验输入", "输入数据").FillWidth().Height(100)
	bare := *p
	bare.Checksum = "无"
	if p.Data != "" {
		b, err := bare.Bytes()
		if err == nil {
			b, err = console.Checksum(p.Checksum, p.Fixed, b)
		}
		if err != nil {
			ui.Text("输入格式无效").Muted()
		} else {
			ui.Text("校验结果").Bold()
			ui.Text(console.HexText(b)).FillWidth().Ellipsis()
		}
	}
}

func (m *Model) bridge() {
	pick("透传方向", &m.bridgeDirection, []string{"双向", "串口 → 网络", "网络 → 串口"})
	ui.Wrap("使用当前网络发送目标。TCP 服务端须选定一个客户端。").FillWidth().Muted()
	if m.bridgeActive {
		if ui.Button("停止透传").Clicked() {
			_ = m.engine.SetBridge(nil)
			m.bridgeActive = false
		}
		return
	}
	if ui.Button("启动透传").Primary().Clicked() {
		key := m.peer
		if m.netMode == "UDP" {
			if address, err := console.UDPRemote(m.cfg.Network.Remote); err != nil {
				m.setError(err)
				return
			} else {
				key = address
			}
		}
		if key == comm.AllPeers {
			m.notice = "透传须选定单个客户端"
			return
		}
		serial, err := m.engine.Destination(comm.Serial, "")
		if err != nil {
			m.setError(err)
			return
		}
		network, err := m.engine.Destination(comm.Network, key)
		if err != nil {
			m.setError(err)
			return
		}
		if err := m.engine.SetBridge(&console.Bridge{Serial: serial, Network: network, Up: m.bridgeDirection != "网络 → 串口", Down: m.bridgeDirection != "串口 → 网络"}); err != nil {
			m.setError(err)
			return
		}
		m.bridgeActive = true
	}
}

func contains(query string, values ...string) bool {
	if query == "" {
		return true
	}
	query = strings.ToLower(query)
	for _, v := range values {
		if strings.Contains(strings.ToLower(v), query) {
			return true
		}
	}
	return false
}

func parseShortcut(input string) (gfx.Modifiers, string, bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(input)), "+")
	var modifiers gfx.Modifiers
	for _, part := range parts[:len(parts)-1] {
		switch strings.TrimSpace(part) {
		case "ctrl":
			modifiers |= gfx.ModifierControl
		case "alt":
			modifiers |= gfx.ModifierAlt
		case "shift":
			modifiers |= gfx.ModifierShift
		case "cmd":
			modifiers |= gfx.ModifierMeta
		case "primary":
			modifiers |= ui.Primary
		default:
			return 0, "", false
		}
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	if len(key) == 1 && strings.Contains("abcdefghijklmnopqrstuvwxyz0123456789", key) {
		return modifiers, key, modifiers&(gfx.ModifierAlt|gfx.ModifierControl|gfx.ModifierMeta|ui.Primary) != 0
	}
	if value, err := strconv.Atoi(strings.TrimPrefix(key, "f")); strings.HasPrefix(key, "f") && err == nil && value >= 1 && value <= 12 {
		return modifiers, key, true
	}
	return 0, "", false
}

func csvType(tool string) string {
	switch tool {
	case "快捷指令":
		return "quick"
	case "批量发送":
		return "batch"
	default:
		return "reply"
	}
}

func (m *Model) importRows(tool string) {
	m.openNative("导入 CSV", func(path string) {
		f, err := os.Open(path)
		if err != nil {
			m.setError(err)
			return
		}
		defer f.Close()
		rows, err := console.ImportCSV(f, csvType(tool))
		if err != nil {
			m.setError(err)
			return
		}
		current := m.rows(tool)
		if len(current)+len(rows) > 1000 {
			m.notice = "最多保存 1000 条记录"
			return
		}
		m.setRows(tool, append(current, rows...))
	})
}

func (m *Model) exportRows(tool string, rows []console.Rule) {
	m.saveNative("导出 CSV", csvType(tool)+".csv", "csv", func(path string) {
		f, err := os.Create(path)
		if err != nil {
			m.setError(err)
			return
		}
		err = console.ExportCSV(f, csvType(tool), rows)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		m.setError(err)
	})
}
