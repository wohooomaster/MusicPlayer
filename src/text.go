package main

import (
	"bytes"
	"encoding/binary"
	"strings"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

var (
	kernel32DLL             = syscall.NewLazyDLL("kernel32.dll")
	procMultiByteToWideChar = kernel32DLL.NewProc("MultiByteToWideChar")
)

// decodeText 把常见编码（UTF-8 / UTF-16 带 BOM / GBK）的文本转成 UTF-8 字符串。
// 本地歌词文件很多是 GBK 编码，这里借助系统 API 做转换，避免引入第三方依赖。
func decodeText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		return strings.TrimSpace(decodeUTF16(b[2:], binary.LittleEndian))
	}
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		return strings.TrimSpace(decodeUTF16(b[2:], binary.BigEndian))
	}
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	b = bytes.Trim(b, "\x00")
	if len(b) == 0 {
		return ""
	}
	if utf8.Valid(b) {
		return strings.TrimSpace(string(b))
	}
	return strings.TrimSpace(gbkToUTF8(b))
}

func decodeUTF16(b []byte, order binary.ByteOrder) string {
	n := len(b) / 2
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		u[i] = order.Uint16(b[i*2:])
	}
	return string(utf16.Decode(u))
}

func gbkToUTF8(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	n, _, _ := procMultiByteToWideChar.Call(936, 0,
		uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0)
	if n == 0 {
		return string(b)
	}
	buf := make([]uint16, n)
	procMultiByteToWideChar.Call(936, 0,
		uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(n))
	return string(utf16.Decode(buf))
}

func utf16LE(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, r := range u {
		binary.LittleEndian.PutUint16(b[i*2:], r)
	}
	return b
}

// decodeID3Text 按 ID3v2 文本帧的编码字节解析内容
func decodeID3Text(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	enc := b[0]
	data := b[1:]
	var s string
	switch enc {
	case 0:
		s = decodeText(data)
	case 1:
		if len(data) >= 2 && ((data[0] == 0xFF && data[1] == 0xFE) || (data[0] == 0xFE && data[1] == 0xFF)) {
			s = decodeText(data)
		} else {
			s = decodeUTF16(data, binary.LittleEndian)
		}
	case 2:
		s = decodeUTF16(data, binary.BigEndian)
	case 3:
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		s = string(data)
	default:
		s = decodeText(data)
	}
	return strings.TrimSpace(strings.Trim(s, "\x00"))
}
