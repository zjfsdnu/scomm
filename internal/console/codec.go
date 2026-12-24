package console

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/text/transform"
	"hash/crc32"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

type Payload struct {
	Data, Format, Encoding, Suffix, Checksum, Fixed string
	Newline                                         string
	Escapes, AT                                     bool
}

// NormalizeNewlines converts line breaks in text to LF, CR or CRLF.
func NormalizeNewlines(text, newline string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	switch newline {
	case "CR":
		return strings.ReplaceAll(text, "\n", "\r")
	case "CRLF":
		return strings.ReplaceAll(text, "\n", "\r\n")
	default:
		return text
	}
}

func Hex(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == ',' {
			return -1
		}
		return r
	}, s)
	return hex.DecodeString(s)
}

func HexText(b []byte) string {
	const digits = "0123456789ABCDEF"
	if len(b) == 0 {
		return ""
	}
	out := make([]byte, 3*len(b)-1)
	for i, v := range b {
		if i > 0 {
			out[3*i-1] = ' '
		}
		out[3*i], out[3*i+1] = digits[v>>4], digits[v&15]
	}
	return string(out)
}

func Decode(b []byte, encoding string) string {
	if encoding == "GBK" {
		text, err := simplifiedchinese.GBK.NewDecoder().Bytes(b)
		if err == nil {
			return string(text)
		}
	}
	return strings.ToValidUTF8(string(b), "�")
}

// DecodeChunk leaves a partial character for the next read on this stream.
func DecodeChunk(b, previous []byte, encoding string) (string, []byte) {
	if len(previous) != 0 {
		joined := make([]byte, 0, len(previous)+len(b))
		b = append(append(joined, previous...), b...)
	}
	if len(b) == 0 {
		return "", nil
	}
	if encoding == "GBK" {
		dst := make([]byte, 3*len(b))
		n, consumed, err := simplifiedchinese.GBK.NewDecoder().Transform(dst, b, false)
		if errors.Is(err, transform.ErrShortSrc) {
			return string(dst[:n]), append([]byte(nil), b[consumed:]...)
		}
		return string(dst[:n]), nil
	}
	for i := len(b) - 1; i >= max(0, len(b)-utf8.UTFMax); i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return Decode(b[:i], encoding), append([]byte(nil), b[i:]...)
			}
			break
		}
	}
	return Decode(b, encoding), nil
}

func textBytes(s, encoding string, escapes bool) ([]byte, error) {
	encode := func(text string) ([]byte, error) {
		if encoding == "GBK" {
			return simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
		}
		return []byte(text), nil
	}
	if !escapes {
		return encode(s)
	}
	var out []byte
	for {
		i := strings.IndexByte(s, '\\')
		if i == -1 {
			tail, err := encode(s)
			return append(out, tail...), err
		}
		prefix, err := encode(s[:i])
		if err != nil {
			return nil, err
		}
		out = append(out, prefix...)
		s = s[i+1:]
		if s == "" {
			return nil, errors.New("转义字符缺少后续内容")
		}
		switch s[0] {
		case 'r':
			out = append(out, '\r')
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case '0':
			out = append(out, 0)
		case '\\':
			out = append(out, '\\')
		case 'x':
			if len(s) < 3 {
				return nil, errors.New("十六进制转义需要两位数字")
			}
			value, err := strconv.ParseUint(s[1:3], 16, 8)
			if err != nil {
				return nil, err
			}
			out = append(out, byte(value))
			s = s[2:]
		default:
			return nil, fmt.Errorf("不支持的转义 \\%c", s[0])
		}
		s = s[1:]
	}
}

func (p Payload) Bytes() ([]byte, error) {
	var data []byte
	var err error
	switch p.Format {
	case "HEX":
		data, err = Hex(p.Data)
	case "", "文本":
		data, err = textBytes(NormalizeNewlines(p.Data, p.Newline), p.Encoding, p.Escapes)
	default:
		return nil, errors.New("未知数据格式")
	}
	if err != nil {
		return nil, err
	}
	if p.AT && p.Format != "HEX" && strings.HasPrefix(strings.ToUpper(string(data)), "AT") {
		data = append([]byte(strings.TrimRight(string(data), "\r\n")), '\r', '\n')
	} else {
		switch p.Suffix {
		case "CRLF":
			data = append(data, '\r', '\n')
		case "CR":
			data = append(data, '\r')
		case "LF":
			data = append(data, '\n')
		}
	}
	check, err := Checksum(p.Checksum, p.Fixed, data)
	return append(data, check...), err
}

var Algorithms = []string{"无", "SUM8", "SUM16", "XOR", "CRC16/MODBUS", "CRC16/CCITT-FALSE", "CRC32/IEEE", "固定字节"}

func Checksum(algo, fixed string, data []byte) ([]byte, error) {
	var value uint16
	switch algo {
	case "", "无":
		return nil, nil
	case "固定字节":
		return Hex(fixed)
	case "SUM8", "SUM16":
		for _, b := range data {
			value += uint16(b)
		}
		if algo == "SUM8" {
			return []byte{byte(value)}, nil
		}
	case "XOR":
		for _, b := range data {
			value ^= uint16(b)
		}
		return []byte{byte(value)}, nil
	case "CRC16/MODBUS":
		value = 0xffff
		for _, b := range data {
			value ^= uint16(b)
			for range 8 {
				if value&1 == 1 {
					value = (value >> 1) ^ 0xa001
				} else {
					value >>= 1
				}
			}
		}
		return binary.LittleEndian.AppendUint16(nil, value), nil
	case "CRC16/CCITT-FALSE":
		value = 0xffff
		for _, b := range data {
			value ^= uint16(b) << 8
			for range 8 {
				if value&0x8000 != 0 {
					value = (value << 1) ^ 0x1021
				} else {
					value <<= 1
				}
			}
		}
	case "CRC32/IEEE":
		return binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(data)), nil
	default:
		return nil, errors.New("未知校验算法")
	}
	return binary.BigEndian.AppendUint16(nil, value), nil
}
