package main

import (
	"os"
	"path/filepath"
	"strings"
)

// lyricKey 归一化歌词文件名，便于与歌名/“歌手 - 歌名”匹配
func lyricKey(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.ReplaceAll(s, "_", " ")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

// hasLyricLocked 调用前必须持有 a.mu
func (a *App) hasLyricLocked(audioPath, artist, title string) bool {
	_, ok := a.lyricPathLocked(audioPath, artist, title)
	return ok
}

// lyricPathLocked 按优先级查找歌词文件，调用前必须持有 a.mu
func (a *App) lyricPathLocked(audioPath, artist, title string) (string, bool) {
	base := strings.TrimSuffix(filepath.Base(audioPath), filepath.Ext(audioPath))
	cands := []string{base}
	if artist != "" && artist != "未知歌手" && title != "" {
		cands = append(cands, artist+" - "+title, artist+"-"+title)
	}
	if title != "" {
		cands = append(cands, title)
	}
	// ① 歌词文件夹（优先）
	for _, c := range cands {
		if p, ok := a.lyricIdx[lyricKey(c)]; ok {
			return p, true
		}
	}
	// ② 音乐目录中的 .lrc
	for _, c := range cands {
		if p, ok := a.musicLrcIdx[lyricKey(c)]; ok {
			return p, true
		}
	}
	// ③ 音频同目录同名 .lrc
	dir := filepath.Dir(audioPath)
	for _, ext := range []string{".lrc", ".LRC"} {
		p := filepath.Join(dir, base+ext)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

func readLyricFile(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	text := decodeText(b)
	return text, text != ""
}
