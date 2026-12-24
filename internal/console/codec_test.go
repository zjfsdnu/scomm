package console

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCodecAndChecksums(t *testing.T) {
	for name, want := range map[string]string{
		"CRC16/MODBUS": "37 4B", "CRC16/CCITT-FALSE": "29 B1", "CRC32/IEEE": "CB F4 39 26",
	} {
		got, err := Checksum(name, "", []byte("123456789"))
		if err != nil || HexText(got) != want {
			t.Fatalf("%s %X %v", name, got, err)
		}
	}
	p := Payload{Data: "中文\\xFF\\r\\n", Format: "文本", Encoding: "GBK", Escapes: true}
	got, err := p.Bytes()
	if want := "D6 D0 CE C4 FF 0D 0A"; err != nil || HexText(got) != want {
		t.Fatal(HexText(got), err)
	}
	p = Payload{Data: "AT+GMR\r", Format: "文本", AT: true, Suffix: "LF"}
	if got, err = p.Bytes(); err != nil || string(got) != "AT+GMR\r\n" {
		t.Fatalf("%q %v", got, err)
	}
	for newline, want := range map[string]string{"LF": "a\nb", "CR": "a\rb", "CRLF": "a\r\nb", "": "a\nb"} {
		p = Payload{Data: "a\r\nb", Format: "文本", Encoding: "UTF-8", Newline: newline}
		if got, err = p.Bytes(); err != nil || string(got) != want {
			t.Fatalf("newline %q: %q %v", newline, got, err)
		}
	}
	p = Payload{Data: "a\\nb", Format: "文本", Encoding: "UTF-8", Newline: "CRLF", Escapes: true}
	if got, err = p.Bytes(); err != nil || string(got) != "a\nb" {
		t.Fatalf("escaped newline: %q %v", got, err)
	}
	p = Payload{Data: "0", Format: "HEX"}
	if _, err = p.Bytes(); err == nil {
		t.Fatal("accepted incomplete HEX byte")
	}
}

func TestCSVRoundTrip(t *testing.T) {
	original := replyRule("规则, 甲", "^PING", "line 1\nline 2")
	original.Payload.Newline = "CRLF"
	var b bytes.Buffer
	if err := ExportCSV(&b, "reply", []Rule{original}); err != nil {
		t.Fatal(err)
	}
	got, err := ImportCSV(&b, "reply")
	if err != nil || fmt.Sprint(got) != fmt.Sprint([]Rule{original}) {
		t.Fatalf("%+v %v", got, err)
	}
	if err := ValidateRules([]Rule{original}); err != nil {
		t.Fatal(err)
	}
}

func TestCSVImportsLegacyColumns(t *testing.T) {
	input := "type,name,enabled,format,encoding,data,escapes,at_crlf,suffix,checksum,fixed_hex,delay_ms,shortcut,match_mode,match\n" +
		"quick,旧指令,true,文本,UTF-8,AT,false,false,无,无,,0,,,\n"
	got, err := ImportCSV(strings.NewReader(input), "quick")
	if err != nil || len(got) != 1 || got[0].Newline != "" {
		t.Fatalf("legacy CSV: %+v %v", got, err)
	}
}

func TestDecodeChunk(t *testing.T) {
	for _, tc := range []struct {
		encoding string
		parts    [][]byte
	}{
		{"UTF-8", [][]byte{{0xe4}, {0xb8}, {0xad, '!'}}},
		{"GBK", [][]byte{{0xd6}, {}, {0xd0, '!'}}},
	} {
		var tail []byte
		var got string
		for _, part := range tc.parts {
			s, next := DecodeChunk(part, tail, tc.encoding)
			got += s
			tail = next
		}
		if got != "中!" || len(tail) != 0 {
			t.Fatalf("%s %q %x", tc.encoding, got, tail)
		}
	}
}

func TestSettingsRestore(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nested", "config.json")
	cfg := Defaults()
	cfg.Dark = true
	cfg.Network.Remote = "[::1]:8080"
	cfg.Serial.Path = "test-port"
	cfg.Rules = []Rule{replyRule("test", "^hello", "world")}
	if err := Save(file, cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, saved) {
		t.Fatalf("configuration changed after reload: %+v", saved)
	}
	cfg.Network.Remote = "127.0.0.1:7070"
	if err := Save(file, cfg); err != nil {
		t.Fatal(err)
	}
	saved, err = Load(file)
	if err != nil || saved.Network.Remote != cfg.Network.Remote {
		t.Fatalf("configuration replacement: %+v, %v", saved.Network, err)
	}
}
