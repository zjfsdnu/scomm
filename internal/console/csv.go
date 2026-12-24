package console

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

var (
	csvColumns            = []string{"type", "name", "enabled", "format", "encoding", "data", "escapes", "at_crlf", "suffix", "checksum", "fixed_hex", "delay_ms", "shortcut", "match_mode", "match"}
	csvColumnsWithNewline = append(append([]string(nil), csvColumns...), "newline")
)

func ExportCSV(w io.Writer, kind string, rows []Rule) error {
	out := csv.NewWriter(w)
	if err := out.Write(csvColumnsWithNewline); err != nil {
		return err
	}
	for _, r := range rows {
		if err := out.Write([]string{kind, r.Name, strconv.FormatBool(r.Enabled), r.Format, r.Encoding, r.Data, strconv.FormatBool(r.Escapes),
			strconv.FormatBool(r.AT), r.Suffix, r.Checksum, r.Fixed, strconv.Itoa(r.DelayMS), r.Shortcut, r.MatchMode, r.Match, r.Newline}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

func ImportCSV(input io.Reader, kind string) ([]Rule, error) {
	const maxFile = 4 << 20
	r := csv.NewReader(io.LimitReader(input, maxFile+1))
	h, err := r.Read()
	if err != nil {
		return nil, err
	}
	h[0] = strings.TrimPrefix(h[0], "\ufeff")
	hasNewline := slices.Equal(h, csvColumnsWithNewline)
	if !hasNewline && !slices.Equal(h, csvColumns) {
		return nil, errors.New("CSV 列名与 SCOMM Viva 格式不符")
	}
	var rows []Rule
	for {
		fields, err := r.Read()
		if r.InputOffset() > maxFile || len(rows) >= 1000 {
			return nil, errors.New("CSV 超过 4 MiB 或 1000 条")
		}
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		n := len(rows) + 2
		if fields[0] != kind || strings.TrimSpace(fields[1]) == "" {
			return nil, fmt.Errorf("第 %d 行类型或名称无效", n)
		}
		enabled, e1 := strconv.ParseBool(fields[2])
		escapes, e2 := strconv.ParseBool(fields[6])
		at, e3 := strconv.ParseBool(fields[7])
		delay, e4 := strconv.Atoi(fields[11])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || delay < 0 || delay > 600000 {
			return nil, fmt.Errorf("第 %d 行布尔值或延迟无效", n)
		}
		newline := ""
		if hasNewline {
			newline = fields[15]
		}
		p := Payload{Format: fields[3], Encoding: fields[4], Data: fields[5], Newline: newline, Escapes: escapes, AT: at, Suffix: fields[8], Checksum: fields[9], Fixed: fields[10]}
		if err := ValidatePayload(p); err != nil {
			return nil, fmt.Errorf("第 %d 行: %w", n, err)
		}
		rows = append(rows, Rule{Command: Command{fields[1], p, enabled, delay, fields[12]}, MatchMode: fields[13], Match: fields[14]})
	}
}

func ValidatePayload(p Payload) error {
	if p.Format != "HEX" && p.Format != "文本" {
		return errors.New("格式须为 HEX 或文本")
	}
	if p.Encoding != "GBK" && p.Encoding != "UTF-8" {
		return errors.New("编码须为 UTF-8 或 GBK")
	}
	if !slices.Contains([]string{"无", "CRLF", "CR", "LF"}, p.Suffix) {
		return errors.New("换行选项无效")
	}
	if p.Newline != "" && !slices.Contains([]string{"LF", "CR", "CRLF"}, p.Newline) {
		return errors.New("内容换行符无效")
	}
	if len(p.Data) > 65536 {
		return errors.New("单条指令最多 64 KiB")
	}
	data, err := p.Bytes()
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("指令内容为空")
	}
	return nil
}
