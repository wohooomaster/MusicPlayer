package main

import (
	"embed"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed web
var webAssets embed.FS

// Config 保存在 exe 同目录的 config.json
type Config struct {
	MusicDir  string  `json:"musicDir"`
	LyricsDir string  `json:"lyricsDir"`
	Volume    float64 `json:"volume"`
	Mode      string  `json:"mode"`
	LastTrack string  `json:"lastTrack"`
	LastPos   float64 `json:"lastPos"`
}

func main() {
	port := flag.Int("port", 0, "本地服务端口，0 表示自动选择空闲端口")
	noWindow := flag.Bool("no-window", false, "启动时不自动打开播放器窗口")
	musicArg := flag.String("dir", "", "临时指定音乐文件夹（不写入配置）")
	flag.Parse()

	baseDir := appDir()
	if f, err := os.OpenFile(filepath.Join(baseDir, "musicplayer.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
		log.SetOutput(io.MultiWriter(f))
		defer f.Close()
	}
	log.SetFlags(log.LstdFlags)
	log.Printf("===== 启动音乐播放器 =====")

	app := newApp(baseDir)
	cfgLoaded := false
	if err := app.loadConfig(); err != nil {
		log.Printf("读取配置失败（使用默认值）: %v", err)
	} else {
		cfgLoaded = true
	}
	if *musicArg != "" {
		if abs, err := filepath.Abs(*musicArg); err == nil {
			app.cfg.MusicDir = abs
		}
	}
	// 默认使用 exe 同级的 music / lyric 文件夹
	musicDir, lyricDir := defaultDirs(baseDir)
	if app.cfg.MusicDir == "" {
		app.cfg.MusicDir = musicDir
	}
	if app.cfg.LyricsDir == "" {
		app.cfg.LyricsDir = lyricDir
	}
	if !cfgLoaded || app.cfg.Volume < 0 || app.cfg.Volume > 1 {
		app.cfg.Volume = 0.8
	}
	if app.cfg.Mode == "" {
		app.cfg.Mode = "order"
	}
	_ = os.MkdirAll(musicDir, 0755)
	_ = os.MkdirAll(lyricDir, 0755)

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatalf("启动本地服务失败: %v", err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	base := fmt.Sprintf("http://127.0.0.1:%d", p)
	app.baseURL = base
	app.server = &http.Server{Handler: app.routes()}

	go func() {
		if err := app.server.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("本地服务退出: %v", err)
		}
		os.Exit(0)
	}()

	log.Printf("播放器地址: %s", base)
	go app.scanLibrary()
	if !*noWindow {
		go launchWindow(base)
	}
	select {}
}

// appDir 返回 exe 所在目录（go run 时回退到当前工作目录）
func appDir() string {
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		lower := strings.ToLower(d)
		if !strings.Contains(lower, "go-build") {
			return d
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

// defaultDirs 返回 exe 同级的音乐、歌词文件夹
func defaultDirs(baseDir string) (string, string) {
	return filepath.Join(baseDir, "music"), filepath.Join(baseDir, "lyric")
}

// pickFolder 调起 Windows 文件夹选择框；取消选择时返回空字符串
func pickFolder(title string) (string, error) {
	tmp, err := os.CreateTemp("", "mp-folder-*.txt")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	os.Remove(tmpPath)
	defer os.Remove(tmpPath)

	script := `Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.ShowInTaskbar = $false
$owner.TopMost = $true
$owner.WindowState = 'Minimized'
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = $env:MP_DIALOG_TITLE
$dialog.ShowNewFolderButton = $true
$result = $dialog.ShowDialog($owner)
if ($result -eq [System.Windows.Forms.DialogResult]::OK) {
  [System.IO.File]::WriteAllText($env:MP_DIALOG_OUT, $dialog.SelectedPath, (New-Object System.Text.UTF8Encoding $false))
}
$owner.Dispose()`
	enc := base64.StdEncoding.EncodeToString(utf16LE(script))
	cmd := exec.Command("powershell.exe", "-NoProfile", "-STA", "-WindowStyle", "Hidden", "-EncodedCommand", enc)
	cmd.Env = append(os.Environ(), "MP_DIALOG_TITLE="+title, "MP_DIALOG_OUT="+tmpPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	b, err := os.ReadFile(tmpPath)
	if err != nil {
		return "", nil // 用户取消
	}
	return strings.TrimSpace(string(b)), nil
}

// launchWindow 优先用 Edge/Chrome 的应用窗口模式打开，找不到再用默认浏览器
func launchWindow(url string) {
	time.Sleep(150 * time.Millisecond)
	var candidates []string
	for _, root := range []string{
		os.Getenv("ProgramFiles"),
		os.Getenv("ProgramFiles(x86)"),
		os.Getenv("LOCALAPPDATA"),
	} {
		if root == "" {
			continue
		}
		candidates = append(candidates,
			filepath.Join(root, `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(root, `Google\Chrome\Application\chrome.exe`))
	}
	for _, exe := range candidates {
		if st, err := os.Stat(exe); err != nil || st.IsDir() {
			continue
		}
		cmd := exec.Command(exe, "--app="+url, "--window-size=1400,900", "--no-first-run")
		if err := cmd.Start(); err == nil {
			log.Printf("已用浏览器应用窗口打开: %s", exe)
			return
		}
	}
	log.Printf("未找到 Edge/Chrome，使用默认浏览器: %s", url)
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}
