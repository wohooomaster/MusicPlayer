package main

import (
	"encoding/binary"
	"io"
	"os"
	"strings"
)

// readFLAC 解析 FLAC 元数据块（STREAMINFO / VORBIS_COMMENT / PICTURE）
func readFLAC(f *os.File, wantPic bool) tagInfo {
	var info tagInfo
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil || string(head) != "fLaC" {
		return info
	}
	for {
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(f, hdr); err != nil {
			return info
		}
		last := hdr[0]&0x80 != 0
		blockType := hdr[0] & 0x7F
		size := int(hdr[1])<<16 | int(hdr[2])<<8 | int(hdr[3])
		if size < 0 {
			return info
		}
		var data []byte
		if blockType == 0 || blockType == 4 || (blockType == 6 && wantPic) {
			buf := make([]byte, size)
			if _, err := io.ReadFull(f, buf); err != nil {
				return info
			}
			data = buf
		} else {
			if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
				return info
			}
		}
		switch blockType {
		case 0:
			if len(data) >= 18 {
				bits := binary.BigEndian.Uint64(data[10:18])
				sampleRate := int(bits >> 44)
				total := int64(bits & 0xFFFFFFFFF)
				if sampleRate > 0 && total > 0 {
					info.dur = float64(total) / float64(sampleRate)
				}
			}
		case 4:
			parseVorbisComment(data, &info)
		case 6:
			info.hasPic = true
			if wantPic {
				if pic, mime := parseFlacPicture(data); len(pic) > 0 {
					info.pic, info.picMime = pic, mime
				}
			}
		}
		if last {
			return info
		}
	}
}

func parseVorbisComment(b []byte, info *tagInfo) {
	readU32 := func() (int, bool) {
		if len(b) < 4 {
			return 0, false
		}
		n := int(binary.LittleEndian.Uint32(b[:4]))
		b = b[4:]
		return n, true
	}
	vendorLen, ok := readU32()
	if !ok || vendorLen < 0 || vendorLen > len(b) {
		return
	}
	b = b[vendorLen:]
	count, ok := readU32()
	if !ok || count < 0 {
		return
	}
	for i := 0; i < count; i++ {
		n, ok := readU32()
		if !ok || n < 0 || n > len(b) {
			return
		}
		item := string(b[:n])
		b = b[n:]
		k, v, found := strings.Cut(item, "=")
		if !found {
			continue
		}
		switch strings.ToUpper(k) {
		case "TITLE":
			if info.title == "" {
				info.title = v
			}
		case "ARTIST":
			if info.artist == "" {
				info.artist = v
			}
		case "ALBUM":
			if info.album == "" {
				info.album = v
			}
		}
	}
}

func parseFlacPicture(b []byte) ([]byte, string) {
	p := 0
	readU32 := func() (int, bool) {
		if p+4 > len(b) {
			return 0, false
		}
		v := int(binary.BigEndian.Uint32(b[p:]))
		p += 4
		return v, true
	}
	if _, ok := readU32(); !ok { // 图片类型
		return nil, ""
	}
	mimeLen, ok := readU32()
	if !ok || mimeLen < 0 || p+mimeLen > len(b) {
		return nil, ""
	}
	mime := string(b[p : p+mimeLen])
	p += mimeLen
	descLen, ok := readU32()
	if !ok || descLen < 0 || p+descLen > len(b) {
		return nil, ""
	}
	p += descLen
	for i := 0; i < 4; i++ { // 宽、高、色深、索引色数
		if _, ok := readU32(); !ok {
			return nil, ""
		}
	}
	dataLen, ok := readU32()
	if !ok || dataLen <= 0 || p+dataLen > len(b) {
		return nil, ""
	}
	return b[p : p+dataLen], mime
}
