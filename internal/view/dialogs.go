package view

import (
	"errors"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"scomm_viva/internal/comm"
	"scomm_viva/internal/console"
)

func (m *Model) dialogs() {
	ui.Modal(&m.toolsDialog, "调试工具", ui.ModalSpec{Width: 480, Height: 480}, m.toolbox, nil)
	ui.Modal(&m.receiveSettings, "接收设置", ui.ModalSpec{Width: 450}, m.receiveOptions, nil)
	ui.Modal(&m.sendSettings, "发送设置", ui.ModalSpec{Width: 450}, m.sendOptions, nil)
	ui.Modal(&m.receiveFiles, "接收文件和日志", ui.ModalSpec{Width: 510}, m.receiveFileOptions, nil)
	ui.Modal(&m.sendFiles, "从文件发送", ui.ModalSpec{Width: 510}, m.sendFileOptions, nil)
	ui.Modal(&m.help, "使用说明", ui.ModalSpec{Width: 480}, func() {
		ui.Column().FillWidth().Gap(8).Children(func() {
			ui.Text("SCOMM Viva " + Version).Muted()
			ui.Wrap("分别打开串口和网络连接。切换左侧标签不会关闭连接。TCP 服务端在网络页选择指定客户端或所有客户端。").FillWidth()
			ui.Wrap("默认 Enter 发送，Shift+Enter 换行。也可用 Ctrl+Enter 或 ⌘+Enter 发送。").FillWidth()
			ui.Wrap("透传使用原始字节，自动应答按收到的帧匹配。接收原始文件时，请先开始保存，再从对端发出数据。").FillWidth()
		})
	}, nil)
	ui.Modal(&m.editOpen, "编辑指令", ui.ModalSpec{Width: 500}, m.editor, func() {
		if ui.Button("保存指令").Primary().Clicked() {
			m.saveEditor()
		}
	})
	ui.Modal(&m.confirmHistory, "清空历史记录", ui.ModalSpec{}, func() {
		ui.Text("清空最近的发送记录？")
	}, func() {
		if ui.Button("清空记录").Primary().Clicked() {
			m.cfg.History = nil
			m.confirmHistory = false
		}
	})
}

func (m *Model) receiveOptions() {
	ui.Column().FillWidth().Gap(8).Children(func() {
		ui.Text("流式分包 · 下次打开连接时应用").Bold().FillWidth().Ellipsis()
		ui.Row().FillWidth().Gap(8).Children(func() {
			ui.Column().Grow(1).Children(func() { field("最大包长（字节）", &m.cfg.FrameMax, "4096") })
			ui.Column().Grow(1).Children(func() { field("空闲间隔（毫秒）", &m.cfg.FrameIdle, "20") })
		})
		field("分包结束符（HEX）", &m.cfg.FrameEnd, "例如 0D 0A")
	})
}

func (m *Model) sendOptions() {
	p := &m.cfg.Drafts[m.index()]
	ui.Column().FillWidth().Gap(8).Children(func() {
		ui.Text(string(m.sendChannel) + "发送").Bold()
		m.payloadOptions(p)
		ui.Checkbox(&m.cfg.EnterSend, "Enter 发送，Shift+Enter 换行")
	})
}

func (m *Model) payloadOptions(p *console.Payload) {
	ui.Row().FillWidth().Gap(8).Children(func() {
		ui.Column().Grow(1).Children(func() { pick("发送换行", &p.Suffix, []string{"无", "CRLF", "LF", "CR"}) })
		ui.Column().Grow(1).Children(func() { pick("自动追加校验", &p.Checksum, console.Algorithms) })
	})
	if p.Format != "HEX" {
		if p.Newline == "" {
			p.Newline = "LF"
		}
		pick("内容换行", &p.Newline, []string{"LF", "CR", "CRLF"})
	}
	if p.Checksum == "固定字节" {
		field("固定字节（HEX）", &p.Fixed, "AA BB")
	}
	ui.Row().FillWidth().Gap(8).Children(func() {
		ui.Checkbox(&p.Escapes, "解释转义符")
		ui.Checkbox(&p.AT, "AT 指令补 CRLF")
	})
}

func (m *Model) editor() {
	r := &m.edit
	ui.Column().FillWidth().Gap(6).Children(func() {
		field("名称", &r.Name, "例如 查询版本")
		if m.editTool == "自动应答" {
			pick("匹配方式", &r.MatchMode, []string{"文本", "HEX", "正则"})
			field("匹配内容", &r.Match, "输入匹配内容")
		}
		ui.Row().FillWidth().Gap(8).Children(func() {
			ui.Column().Grow(1).Children(func() { pick("数据格式", &r.Format, formats) })
			ui.Column().Grow(1).Children(func() { pick("字符编码", &r.Encoding, encodings) })
		})
		ui.TextArea(&r.Data, "数据", "输入内容").Height(64).FillWidth()
		if m.editTool == "快捷指令" {
			field("快捷键", &r.Shortcut, "例如 Ctrl+Alt+1 或 F6")
		} else {
			field("发送前延迟（毫秒）", &m.editDelay, "0")
		}
		m.payloadOptions(&r.Payload)
		if m.notice != "" {
			ui.Text(m.notice).Color(m.theme.Danger).FillWidth().Ellipsis()
		}
	})
}

func (m *Model) sendFileOptions() {
	ui.Column().FillWidth().Gap(8).Children(func() {
		previous := m.sendChannel
		ui.Tabs(&m.sendChannel, channels, func(c comm.Channel) string { return string(c) })
		if previous != m.sendChannel {
			m.selectChannel(m.sendChannel)
		}
		ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Text(m.file.path).Grow(1).Ellipsis()
			if ui.Button("选择发送文件").Clicked() {
				m.openNative("选择发送文件", func(path string) { m.file.path = path })
			}
		})
		ui.Row().FillWidth().Gap(8).Children(func() {
			ui.Column().Grow(1).Children(func() { field("分块字节数", &m.file.chunk, "1024") })
			ui.Column().Grow(1).Children(func() { field("块间隔（毫秒）", &m.file.gap, "0") })
		})
		active, progress := m.engine.Progress(m.sendChannel)
		if active {
			ui.Text(progress).Muted()
			if ui.Button("取消发送").Clicked() {
				m.engine.Cancel(m.sendChannel)
			}
		} else if ui.Button("发送原始文件").Primary().Disabled(m.file.path == "").Clicked() {
			m.sendFile()
		}
		if m.notice != "" {
			ui.Text(m.notice).FillWidth().Ellipsis().Color(m.theme.Danger)
		}
	})
}

func (m *Model) receiveFileOptions() {
	ui.Column().FillWidth().Gap(8).Children(func() {
		ui.Tabs(&m.receiveChannel, channels, func(c comm.Channel) string { return string(c) })
		channel := m.receiveChannel
		if m.engine.Capturing(channel) {
			if ui.Button("停止保存接收文件").Clicked() {
				m.setError(m.engine.Capture(channel, ""))
			}
		} else if ui.Button("保存接收原始字节").Clicked() {
			m.saveNative("保存接收数据", "receive.bin", "bin", func(path string) { m.setError(m.engine.Capture(channel, path)) })
		}
		ui.Divider()
		pick("磁盘日志模式", &m.diskMode, []string{"时间戳日志", "按日滚动"})
		if m.diskPath == "" {
			if ui.Button("开始写入日志").Clicked() {
				m.startDiskLog()
			}
		} else {
			ui.Text(m.diskPath).FillWidth().Ellipsis().Muted()
			if ui.Button("停止写入日志").Clicked() {
				m.setError(m.engine.LogTo("", false))
				m.diskPath = ""
			}
		}
		if m.notice != "" {
			ui.Text(m.notice).FillWidth().Ellipsis().Color(m.theme.Danger)
		}
	})
}

func (m *Model) sendFile() {
	chunk, err := number(m.file.chunk, 1, 65507, "文件分块大小")
	if err != nil {
		m.setError(err)
		return
	}
	gap, err := number(m.file.gap, 0, 60000, "块间隔")
	if err != nil {
		m.setError(err)
		return
	}
	d, err := m.destination()
	if err != nil {
		m.setError(err)
		return
	}
	m.setError(m.engine.File(d, m.file.path, chunk, time.Duration(gap)*time.Millisecond))
}

func (m *Model) startDiskLog() {
	save := func(path string, daily bool) {
		if err := m.engine.LogTo(path, daily); err != nil {
			m.setError(err)
		} else {
			m.diskPath = path
		}
	}
	if m.diskMode == "按日滚动" {
		m.requestPicker(func() {
			path, err := app.OpenDirectory(app.OpenDirectoryOptions{Title: "选择日志目录"})
			if err != nil {
				m.pickerError(err)
				return
			}
			save(path, true)
		})
	} else {
		m.saveNative("保存日志", "scomm.jsonl", "jsonl", func(path string) { save(path, false) })
	}
}

func (m *Model) openNative(title string, done func(string)) {
	m.requestPicker(func() {
		paths, err := app.OpenFiles(app.OpenFileOptions{Title: title})
		if err != nil {
			m.pickerError(err)
			return
		}
		if len(paths) > 0 {
			done(paths[0])
		}
	})
}

func (m *Model) saveNative(title, name, ext string, done func(string)) {
	m.requestPicker(func() {
		path, err := app.SaveFile(app.SaveFileOptions{Title: title, SuggestedName: name, DefaultExtension: ext})
		if err != nil {
			m.pickerError(err)
			return
		}
		if path != "" {
			done(path)
		}
	})
}

func (m *Model) pickerError(err error) {
	if !errors.Is(err, app.ErrCanceled) {
		m.setError(err)
	}
}
