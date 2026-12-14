package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App 播放器服务的全局状态
type App struct {
	baseURL string
	server  *http.Server
	cfgPath string

	mu           sync.Mutex
	cfg          Config
	tracks       []Track
	trackIndex   map[string]Track
	lyricIdx     map[string]string
	musicLrcIdx  map[string]string
	scanning     bool
	needRescan   bool
	scanMsg      string

	coverMu sync.Mutex
	covers  map[string]coverEntry
}

func newApp(dir string) *App {
	return &App{
		cfgPath:     filepath.Join(dir, "config.json"),
		covers:      map[string]coverEntry{},
		lyricIdx:    map[string]string{},
		musicLrcIdx: map[string]string{},
		trackIndex:  map[string]Track{},
	}
}

func (a *App) loadConfig() error {
	b, err := os.ReadFile(a.cfgPath)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &a.cfg)
}

func (a *App) saveConfig() {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(a.cfgPath, b, 0644); err != nil {
		log.Printf("保存配置失败: %v", err)
	}
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		log.Fatalf("读取内置页面失败: %v", err)
	}
	files := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/state", a.handleState)
	mux.HandleFunc("/api/settings", a.handleSettings)
	mux.HandleFunc("/api/rescan", a.handleRescan)
	mux.HandleFunc("/api/pick-folder", a.handlePickFolder)
	mux.HandleFunc("/api/reveal", a.handleReveal)
	mux.HandleFunc("/api/quit", a.handleQuit)
	mux.HandleFunc("/media", a.handleMedia)
	mux.HandleFunc("/cover", a.handleCover)
	mux.HandleFunc("/lyric", a.handleLyric)
	return a.guard(mux)
}

// guard 限制只允许本机页面访问，避免其他网站调用本地接口
func (a *App) guard(next http.Handler) http.Handler {
	wantHost := strings.TrimPrefix(a.baseURL, "http://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != wantHost {
			http.Error(w, "只允许本机访问", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != a.baseURL {
			http.Error(w, "非法来源", http.StatusForbidden)
			return
		}
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("请求处理异常 %s %s: %v", r.Method, r.URL.Path, rec)
				http.Error(w, "服务器内部错误", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func (a *App) handleState(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	resp := struct {
		Config   Config  `json:"config"`
		Tracks   []Track `json:"tracks"`
		Scanning bool    `json:"scanning"`
		Message  string  `json:"message"`
	}{a.cfg, a.tracks, a.scanning, a.scanMsg}
	a.mu.Unlock()
	if resp.Tracks == nil {
		resp.Tracks = []Track{}
	}
	writeJSON(w, resp)
}

type settingsReq struct {
	MusicDir  *string  `json:"musicDir"`
	LyricsDir *string  `json:"lyricsDir"`
	Volume    *float64 `json:"volume"`
	Mode      *string  `json:"mode"`
	LastTrack *string  `json:"lastTrack"`
	LastPos   *float64 `json:"lastPos"`
}

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "只支持 POST", http.StatusMethodNotAllowed)
		return
	}
	var req settingsReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "请求内容无效", http.StatusBadRequest)
		return
	}
	rescan := false
	a.mu.Lock()
	if req.MusicDir != nil {
		p := cleanDir(*req.MusicDir)
		if p != a.cfg.MusicDir {
			a.cfg.MusicDir = p
			rescan = true
		}
	}
	if req.LyricsDir != nil {
		p := cleanDir(*req.LyricsDir)
		if p != a.cfg.LyricsDir {
			a.cfg.LyricsDir = p
			rescan = true
		}
	}
	if req.Volume != nil {
		v := *req.Volume
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		a.cfg.Volume = v
	}
	if req.Mode != nil {
		switch *req.Mode {
		case "order", "single", "shuffle":
			a.cfg.Mode = *req.Mode
		}
	}
	if req.LastTrack != nil {
		a.cfg.LastTrack = *req.LastTrack
	}
	if req.LastPos != nil && *req.LastPos >= 0 {
		a.cfg.LastPos = *req.LastPos
	}
	a.mu.Unlock()
	a.saveConfig()
	if rescan {
		a.mu.Lock()
		a.scanMsg = "正在扫描音乐文件夹…"
		a.mu.Unlock()
		go a.scanLibrary()
	}
	a.handleState(w, r)
}

func (a *App) handleRescan(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.scanMsg = "正在扫描音乐文件夹…"
	a.mu.Unlock()
	go a.scanLibrary()
	a.handleState(w, r)
}

func (a *App) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	title := "请选择音乐文件夹"
	if kind == "lyrics" {
		title = "请选择歌词文件夹"
	}
	p, err := pickFolder(title)
	if err != nil {
		log.Printf("打开文件夹选择框失败: %v", err)
		http.Error(w, "打开文件夹选择框失败", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"path": p})
}

func (a *App) handleReveal(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	a.mu.Lock()
	musicDir := a.cfg.MusicDir
	lyricsDir := a.cfg.LyricsDir
	a.mu.Unlock()
	target := musicDir
	if kind == "lyrics" {
		if lyricsDir != "" {
			target = lyricsDir
		} else if musicDir != "" {
			target = filepath.Join(musicDir, "lyrics")
		}
	}
	if target == "" {
		http.Error(w, "文件夹还没有设置", http.StatusBadRequest)
		return
	}
	_ = os.MkdirAll(target, 0755)
	_ = exec.Command("explorer", target).Start()
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) handleQuit(w http.ResponseWriter, r *http.Request) {
	a.saveConfig()
	writeJSON(w, map[string]bool{"ok": true})
	go func() {
		time.Sleep(150 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = a.server.Shutdown(ctx)
	}()
}

func (a *App) handleMedia(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	a.mu.Lock()
	root := a.cfg.MusicDir
	a.mu.Unlock()
	ext := strings.ToLower(filepath.Ext(p))
	if root == "" || !within(root, p) || !audioExts[ext] {
		http.NotFound(w, r)
		return
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	if ct := audioContentType(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, p)
}

func (a *App) handleCover(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	a.mu.Lock()
	root := a.cfg.MusicDir
	a.mu.Unlock()
	if root == "" || !within(root, p) || !audioExts[strings.ToLower(filepath.Ext(p))] {
		http.NotFound(w, r)
		return
	}
	entry, ok := a.coverFor(p)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", entry.mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(entry.data)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(entry.data)
}

func (a *App) handleLyric(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	a.mu.Lock()
	root := a.cfg.MusicDir
	if root == "" || !within(root, p) {
		a.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	tr := a.trackIndex[p]
	lyricPath, ok := a.lyricPathLocked(p, tr.Artist, tr.Title)
	a.mu.Unlock()

	text := ""
	if ok {
		if t, good := readLyricFile(lyricPath); good {
			text = t
		} else {
			ok = false
		}
	}
	writeJSON(w, map[string]any{
		"found": ok,
		"file":  lyricPath,
		"text":  text,
	})
}

func cleanDir(p string) string {
	p = strings.TrimSpace(strings.Trim(p, `"`))
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}
