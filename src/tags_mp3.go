package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strings"
)

// tagInfo 是从音频文件里读出的元数据
type tagInfo struct {
	title   string
	artist  string
	album   string
	dur     float64
	pic     []byte
	picMime string
	hasPic  bool
}

type id3Result struct {
	title   string
	artist  string
	album   string
	pic     []byte
	picMime string
	hasPic  bool
}

// readMP3 解析 ID3v2 / ID3v1 标签，并估算时长
func readMP3(f *os.File, wantPic bool) tagInfo {
	var info tagInfo
	var fsize int64
	if st, err := f.Stat(); err == nil {
		fsize = st.Size()
	}
	var audioStart int64
	head := make([]byte, 10)
	if _, err := io.ReadFull(f, head); err == nil && string(head[:3]) == "ID3" {
		ver := int(head[3])
		flags := head[5]
		size := int64(head[6])<<21 | int64(head[7])<<14 | int64(head[8])<<7 | int64(head[9])
		body := make([]byte, size)
		n, _ := io.ReadFull(f, body)
		res := parseID3(body[:n], ver, flags, wantPic)
		info.title, info.artist, info.album = res.title, res.artist, res.album
		info.hasPic, info.pic, info.picMime = res.hasPic, res.pic, res.picMime
		audioStart = 10 + size
		if flags&0x10 != 0 {
			audioStart += 10 // 带尾部标签
		}
	}
	// ID3v1（老格式，常出现在中文 mp3 里）
	if fsize >= 128 {
		buf := make([]byte, 128)
		if _, err := f.ReadAt(buf, fsize-128); err == nil && string(buf[:3]) == "TAG" {
			if info.title == "" {
				info.title = decodeText(buf[3:33])
			}
			if info.artist == "" {
				info.artist = decodeText(buf[33:63])
			}
			if info.album == "" {
				info.album = decodeText(buf[63:93])
			}
			fsize -= 128
		}
	}
	if audioStart < 0 || audioStart > fsize {
		audioStart = 0
	}
	info.dur = mp3Duration(f, audioStart, fsize-audioStart)
	return info
}

func parseID3(b []byte, ver int, flags byte, wantPic bool) id3Result {
	var res id3Result
	if flags&0x40 != 0 && len(b) >= 4 {
		if ver == 4 {
			sz := int(synchsafe(b[:4]))
			if sz >= 6 && sz <= len(b) {
				b = b[sz:]
			}
		} else if ver == 3 {
			sz := int(binary.BigEndian.Uint32(b[:4]))
			if sz+4 <= len(b) {
				b = b[sz+4:]
			}
		}
	}
	frameIDLen, frameHeaderLen := 4, 10
	if ver == 2 {
		frameIDLen, frameHeaderLen = 3, 6
	}
	for len(b) >= frameHeaderLen {
		id := string(b[:frameIDLen])
		if strings.Trim(id, "\x00") == "" {
			break
		}
		var size int
		switch {
		case ver == 2:
			size = int(b[3])<<16 | int(b[4])<<8 | int(b[5])
		case ver == 4:
			size = int(synchsafe(b[4:8]))
		default:
			size = int(binary.BigEndian.Uint32(b[4:8]))
		}
		if size < 0 || frameHeaderLen+size > len(b) {
			break
		}
		data := b[frameHeaderLen : frameHeaderLen+size]
		switch id {
		case "TIT2", "TT2":
			res.title = decodeID3Text(data)
		case "TPE1", "TP1":
			res.artist = decodeID3Text(data)
		case "TALB", "TAL":
			res.album = decodeID3Text(data)
		case "APIC", "PIC":
			if !res.hasPic {
				res.hasPic = true
				if wantPic {
					if pic, mime := parseAPIC(data, ver); len(pic) > 0 {
						res.pic, res.picMime = pic, mime
					}
				}
			}
		}
		b = b[frameHeaderLen+size:]
	}
	return res
}

func parseAPIC(data []byte, ver int) ([]byte, string) {
	if len(data) < 4 {
		return nil, ""
	}
	enc := data[0]
	p := 1
	var mime string
	if ver == 2 {
		if p+3 > len(data) {
			return nil, ""
		}
		switch strings.ToUpper(string(data[p : p+3])) {
		case "PNG":
			mime = "image/png"
		default:
			mime = "image/jpeg"
		}
		p += 3
	} else {
		i := bytes.IndexByte(data[p:], 0)
		if i < 0 {
			return nil, ""
		}
		mime = strings.ToLower(string(data[p : p+i]))
		p += i + 1
	}
	if p >= len(data) {
		return nil, ""
	}
	p++ // 图片类型
	// 跳过描述
	if enc == 1 || enc == 2 {
		for p+1 < len(data) {
			if data[p] == 0 && data[p+1] == 0 {
				p += 2
				break
			}
			p += 2
		}
	} else {
		i := bytes.IndexByte(data[p:], 0)
		if i < 0 {
			return nil, ""
		}
		p += i + 1
	}
	if p >= len(data) {
		return nil, ""
	}
	if mime == "" {
		mime = "image/jpeg"
	}
	return data[p:], mime
}

func synchsafe(b []byte) uint32 {
	return uint32(b[0])<<21 | uint32(b[1])<<14 | uint32(b[2])<<7 | uint32(b[3])
}

// mp3Duration 通过 Xing/Info 头或 CBR 码率估算时长
func mp3Duration(f *os.File, start, size int64) float64 {
	if size <= 0 {
		return 0
	}
	frameLen, samples, sampleRate, bitrate, ok := mp3FirstFrame(f, start)
	if !ok {
		return 0
	}
	if n := mp3XingFrames(f, start, int64(frameLen)); n > 0 && sampleRate > 0 {
		return float64(n) * float64(samples) / float64(sampleRate)
	}
	if bitrate > 0 {
		return float64(size) * 8 / float64(bitrate)
	}
	return 0
}

func mp3FirstFrame(f *os.File, start int64) (frameLen, samples, sampleRate, bitrate int, ok bool) {
	buf := make([]byte, 4096)
	n, _ := f.ReadAt(buf, start)
	if n < 4 {
		return
	}
	buf = buf[:n]
	for i := 0; i+4 <= len(buf); i++ {
		if buf[i] != 0xFF {
			continue
		}
		if frameLen, samples, sampleRate, bitrate, ok = parseMP3Header(buf[i:]); ok {
			return
		}
	}
	return
}

func parseMP3Header(b []byte) (frameLen, samples, sampleRate, bitrate int, ok bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return
	}
	verBits := (b[1] >> 3) & 3 // 0:MPEG2.5 2:MPEG2 3:MPEG1
	layer := (b[1] >> 1) & 3   // 1:Layer3 2:Layer2 3:Layer1
	bitrateIdx := int(b[2] >> 4)
	srIdx := int((b[2] >> 2) & 3)
	padding := int((b[2] >> 1) & 1)
	if verBits == 1 || layer == 0 || bitrateIdx == 0 || bitrateIdx == 15 || srIdx == 3 {
		return
	}
	var brTable []int
	switch {
	case layer == 1: // Layer III
		if verBits == 3 {
			brTable = []int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
		} else {
			brTable = []int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
		}
	case layer == 2: // Layer II
		if verBits == 3 {
			brTable = []int{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384}
		} else {
			brTable = []int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
		}
	default: // Layer I
		if verBits == 3 {
			brTable = []int{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448}
		} else {
			brTable = []int{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256}
		}
	}
	bitrate = brTable[bitrateIdx] * 1000

	srTab := [3]int{44100, 48000, 32000}
	sr := srTab[srIdx]
	if verBits == 2 {
		sr /= 2
	} else if verBits == 0 {
		sr /= 4
	}
	sampleRate = sr

	switch layer {
	case 3: // Layer I
		samples = 384
		frameLen = (12*bitrate/sr + padding) * 4
	case 2: // Layer II
		samples = 1152
		frameLen = 144*bitrate/sr + padding
	default: // Layer III
		if verBits == 3 {
			samples = 1152
			frameLen = 144*bitrate/sr + padding
		} else {
			samples = 576
			frameLen = 72*bitrate/sr + padding
		}
	}
	ok = frameLen > 4 && sampleRate > 0 && bitrate > 0
	return
}

func mp3XingFrames(f *os.File, start, frameLen int64) int {
	if frameLen <= 4 || frameLen > 8192 {
		return 0
	}
	buf := make([]byte, frameLen)
	if _, err := f.ReadAt(buf, start); err != nil {
		return 0
	}
	off := 4
	if buf[1]&0x01 == 0 {
		off += 2 // 有 CRC 校验
	}
	mono := (buf[3]>>6)&3 == 3
	ver1 := (buf[1]>>3)&3 == 3
	side := 32
	if mono {
		side = 17
	}
	if !ver1 {
		side = 17
		if mono {
			side = 9
		}
	}
	off += side
	if off+8 > len(buf) {
		return 0
	}
	tag := string(buf[off : off+4])
	if tag != "Xing" && tag != "Info" {
		return 0
	}
	flags := binary.BigEndian.Uint32(buf[off+4 : off+8])
	if flags&1 == 0 || off+12 > len(buf) {
		return 0
	}
	return int(binary.BigEndian.Uint32(buf[off+8 : off+12]))
}
