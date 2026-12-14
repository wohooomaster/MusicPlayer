package main

import (
	"encoding/binary"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var audioExts = map[string]bool{
	".mp3":  true,
	".flac": true,
	".wav":  true,
	".m4a":  true,
	".ogg":  true,
	".opus": true,
	".aac":  true,
}

// Track 音乐库中的一首歌
type Track struct {
	ID       string  `json:"id"`
	File     string  `json:"file"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Duration float64 `json:"duration"`
	Size     int64   `json:"size"`
	HasLyric bool    `json:"hasLyric"`
	HasCover bool    `json:"hasCover"`
}

func skipDirName(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, ".") ||
		n == "$recycle.bin" ||
		n == "system volume information" ||
		n == "@eadir"
}

// scanLibrary 递归扫描音乐目录，同时建立歌词索引
func (a *App) scanLibrary() {
	a.mu.Lock()
	if a.scanning {
		a.needRescan = true
		a.mu.Unlock()
		return
	}
	a.scanning = true
	a.needRescan = false
	a.scanMsg = "正在扫描音乐文件夹…"
	musicDir := a.cfg.MusicDir
	lyricsDir := a.cfg.LyricsDir
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.scanning = false
		a.scanMsg = ""
		pending := a.needRescan
		a.needRescan = false
		a.mu.Unlock()
		if pending {
			go a.scanLibrary()
		}
	}()

	log.Printf("开始扫描音乐目录: %q 歌词目录: %q", musicDir, lyricsDir)

	tracks := []Track{}
	musicLrc := []string{}
	lyricLrc := []string{}
	coverDirs := map[string]bool{}
	if musicDir != "" {
		err := filepath.WalkDir(musicDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != musicDir && skipDirName(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext == ".lrc" {
				musicLrc = append(musicLrc, p)
				return nil
			}
			if !audioExts[ext] {
				return nil
			}
			var size int64
			if info, ierr := d.Info(); ierr == nil {
				size = info.Size()
			}
			dir := filepath.Dir(p)
			local, ok := coverDirs[dir]
			if !ok {
				_, local = localCover(dir)
				coverDirs[dir] = local
			}
			t := newTrack(p, size)
			if local {
				t.HasCover = true
			}
			tracks = append(tracks, t)
			return nil
		})
		if err != nil {
			log.Printf("扫描音乐目录出错: %v", err)
		}
	}
	if lyricsDir != "" {
		err := filepath.WalkDir(lyricsDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != lyricsDir && skipDirName(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.EqualFold(filepath.Ext(p), ".lrc") {
				lyricLrc = append(lyricLrc, p)
			}
			return nil
		})
		if err != nil {
			log.Printf("扫描歌词目录出错: %v", err)
		}
	}

	// 歌词文件夹优先，其次音乐目录里的 .lrc
	idx := map[string]string{}
	for _, p := range lyricLrc {
		key := lyricKey(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
		if key == "" {
			continue
		}
		if _, ok := idx[key]; !ok {
			idx[key] = p
		}
	}
	musicIdx := map[string]string{}
	for _, p := range musicLrc {
		key := lyricKey(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
		if key == "" {
			continue
		}
		if _, ok := musicIdx[key]; !ok {
			musicIdx[key] = p
		}
	}

	sort.Slice(tracks, func(i, j int) bool {
		if tracks[i].Title != tracks[j].Title {
			return tracks[i].Title < tracks[j].Title
		}
		return tracks[i].File < tracks[j].File
	})

	a.mu.Lock()
	a.lyricIdx = idx
	a.musicLrcIdx = musicIdx
	a.trackIndex = make(map[string]Track, len(tracks))
	for i := range tracks {
		tracks[i].HasLyric = a.hasLyricLocked(tracks[i].ID, tracks[i].Artist, tracks[i].Title)
		a.trackIndex[tracks[i].ID] = tracks[i]
	}
	a.tracks = tracks
	a.mu.Unlock()

	a.coverMu.Lock()
	a.covers = map[string]coverEntry{}
	a.coverMu.Unlock()
	log.Printf("扫描完成，共 %d 首歌曲，%d 个歌词文件", len(tracks), len(idx)+len(musicIdx))
}

func newTrack(path string, size int64) Track {
	t := Track{ID: path, File: filepath.Base(path), Size: size}
	title, artist, album, dur, hasPic := readTags(path)
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if strings.TrimSpace(title) == "" {
		if i := strings.Index(base, " - "); i > 0 {
			if artist == "" {
				artist = strings.TrimSpace(base[:i])
			}
			title = strings.TrimSpace(base[i+3:])
		} else {
			title = base
		}
	}
	if strings.TrimSpace(artist) == "" {
		artist = "未知歌手"
	}
	if strings.TrimSpace(album) == "" {
		album = "未知专辑"
	}
	t.Title = strings.TrimSpace(title)
	t.Artist = strings.TrimSpace(artist)
	t.Album = strings.TrimSpace(album)
	t.Duration = dur
	t.HasCover = hasPic
	return t
}

func readTags(path string) (title, artist, album string, dur float64, hasPic bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		info := readMP3(f, false)
		return info.title, info.artist, info.album, info.dur, info.hasPic
	case ".flac":
		info := readFLAC(f, false)
		return info.title, info.artist, info.album, info.dur, info.hasPic
	case ".wav":
		return "", "", "", wavDuration(f), false
	}
	return
}

func wavDuration(f *os.File) float64 {
	head := make([]byte, 12)
	if _, err := io.ReadFull(f, head); err != nil ||
		string(head[:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return 0
	}
	var byteRate uint32
	var dataSize uint32
	for {
		ch := make([]byte, 8)
		if _, err := io.ReadFull(f, ch); err != nil {
			break
		}
		id := string(ch[:4])
		size := binary.LittleEndian.Uint32(ch[4:])
		if id == "fmt " {
			buf := make([]byte, size)
			if _, err := io.ReadFull(f, buf); err != nil {
				return 0
			}
			if len(buf) >= 12 {
				byteRate = binary.LittleEndian.Uint32(buf[8:12])
			}
			continue
		}
		if id == "data" {
			dataSize = size
			if cur, err := f.Seek(0, io.SeekCurrent); err == nil {
				if st, err := f.Stat(); err == nil {
					left := st.Size() - cur
					if left > 0 && (int64(size) > left || size == 0) {
						dataSize = uint32(left)
					}
				}
			}
			break
		}
		if _, err := f.Seek(int64(size+(size&1)), io.SeekCurrent); err != nil {
			break
		}
	}
	if byteRate == 0 || dataSize == 0 {
		return 0
	}
	return float64(dataSize) / float64(byteRate)
}

// ---- 封面 ----

type coverEntry struct {
	data []byte
	mime string
}

func (a *App) coverFor(path string) (coverEntry, bool) {
	a.coverMu.Lock()
	if e, ok := a.covers[path]; ok {
		a.coverMu.Unlock()
		return e, len(e.data) > 0
	}
	a.coverMu.Unlock()

	e, ok := loadCover(path)
	if !ok {
		e = coverEntry{}
	}
	a.coverMu.Lock()
	if len(a.covers) > 80 {
		a.covers = map[string]coverEntry{}
	}
	a.covers[path] = e
	a.coverMu.Unlock()
	return e, ok
}

func loadCover(path string) (coverEntry, bool) {
	if p, ok := localCover(filepath.Dir(path)); ok {
		if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
			mime := mimeByExt(p)
			if mime == "" {
				mime = http.DetectContentType(b)
			}
			return coverEntry{data: b, mime: mime}, true
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return coverEntry{}, false
	}
	defer f.Close()
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		info := readMP3(f, true)
		if len(info.pic) > 0 {
			mime := info.picMime
			if mime == "" || mime == "image/jpg" {
				mime = http.DetectContentType(info.pic)
			}
			return coverEntry{data: info.pic, mime: mime}, true
		}
	case ".flac":
		info := readFLAC(f, true)
		if len(info.pic) > 0 {
			mime := info.picMime
			if mime == "" {
				mime = http.DetectContentType(info.pic)
			}
			return coverEntry{data: info.pic, mime: mime}, true
		}
	}
	return coverEntry{}, false
}

func localCover(dir string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	files := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		files[strings.ToLower(e.Name())] = filepath.Join(dir, e.Name())
	}
	names := []string{
		"cover.jpg", "folder.jpg", "front.jpg", "album.jpg", "albumart.jpg",
		"cover.jpeg", "folder.jpeg", "cover.png", "folder.png",
	}
	for _, n := range names {
		if p, ok := files[n]; ok {
			return p, true
		}
	}
	return "", false
}

func mimeByExt(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	}
	return ""
}

func audioContentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp3":
		return "audio/mpeg"
	case ".flac":
		return "audio/flac"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".opus":
		return "audio/ogg"
	case ".aac":
		return "audio/aac"
	}
	return ""
}

// within 判断 p 是否位于 root 目录内（防止越权读取文件）
func within(root, p string) bool {
	if root == "" || p == "" {
		return false
	}
	r, err1 := filepath.Abs(root)
	q, err2 := filepath.Abs(p)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(r, q)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}
