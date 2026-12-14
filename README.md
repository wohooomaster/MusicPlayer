A musicplayer entirely created by AI：）

# 静听 · 本地音乐播放器 使用说明

一个完全离线的本地音乐播放器，界面参考千千静听 / 网易云音乐：把音乐放进 `music` 文件夹即可自动导入，歌词统一放在 `lyric` 文件夹里自动匹配并滚动显示。不需要联网，不会上传任何文件。

## 一、目录结构

```
musicplayer/
├─ musicplayer.exe     播放器主程序（双击运行）
├─ 使用说明.md          本说明
├─ src/                全部源代码（Go 后端 + 网页界面）
│  ├─ go.mod
│  ├─ main.go / server.go / library.go / lyric.go
│  ├─ tags_mp3.go / tags_flac.go / text.go
│  └─ web/             index.html / style.css / app.js
├─ music/              音乐文件夹（可包含多级子文件夹）
└─ lyric/              歌词文件夹（可包含多级子文件夹）
```

运行后程序会在 exe 同级目录自动生成两个文件（可随时删除）：

- `config.json`：音乐 / 歌词文件夹、音量、播放模式、上次播放进度
- `musicplayer.log`：运行日志，排查问题用

## 二、启动

双击 `musicplayer.exe`。

程序会在本机启动一个只监听 `127.0.0.1` 的本地服务，并优先用 Edge / Chrome 的「应用窗口」打开（没有地址栏，看起来像一个独立播放器窗口）；如果找不到 Edge / Chrome，则用系统默认浏览器打开。

默认使用 exe 同级的 `music` 和 `lyric` 文件夹（不存在会自动创建）。也可以点右上角 **选择音乐文件夹 / 选择歌词文件夹** 换成其他位置。

关闭播放器：点右上角 **退出** 按钮（直接关掉浏览器窗口不会结束后台程序）。

## 三、功能

- 递归扫描 `music` 文件夹（含多级子文件夹），支持 `mp3 / flac / wav / m4a / ogg / opus / aac`
- 读取标签：MP3（ID3v2 / ID3v1）、FLAC（Vorbis Comment），标题 / 歌手 / 专辑；读不到时用文件名（"歌手 - 歌名" 会自动拆分）
- 播放：播放 / 暂停、上一首 / 下一首、拖动进度、音量、静音
- 播放模式：顺序播放 / 单曲循环 / 随机播放（底部「顺序」按钮点击切换）
- 音乐库搜索（歌名 / 歌手 / 专辑 / 文件名）
- 播放列表（在音乐库点击歌曲后生成，可点击切换、可清空）
- 歌词：逐行时间轴、当前行高亮、自动滚动、点击歌词行跳转
- 封面：优先同目录封面图，其次音频内嵌封面，都没有则显示占位图
- 媒体键：键盘 / 系统媒体控制（Media Session）
- 记住上次播放的歌曲、进度、音量与播放模式；下次启动自动恢复（不自动播放，需点一下播放）

## 四、歌词规则（自动导入）

所有歌词建议统一放进 `lyric` 文件夹，程序按以下优先级查找 `.lrc`：

1. **`lyric` 歌词文件夹**（递归子目录）中的：`歌名.lrc` 或 `歌手 - 歌名.lrc`
2. **`music` 音乐目录里的 `.lrc`**（含 `music/lyrics` 等子目录）
3. **歌曲同目录**下的同名歌词：`歌曲.mp3` → `歌曲.lrc`

说明：

- 同名时以 `lyric` 文件夹里的歌词为准
- 支持带 `[offset:xxx]` 偏移、一行多个时间戳的 LRC
- 自动识别编码：UTF-8、UTF-16（带 BOM）、GBK；中文歌词乱码问题已处理
- 新增歌词后，点一下 **刷新** 按钮重新扫描即可生效
- 点中间区域的 **打开歌词文件夹** 可直接在资源管理器里打开 `lyric` 目录

## 五、封面规则

1. 音频同目录的 `cover.jpg` / `folder.jpg` / `front.jpg` / `album.jpg` / `albumart.jpg`（也支持 png）
2. 音频内嵌封面（MP3 APIC、FLAC PICTURE）
3. 都没有时显示渐变占位图

## 六、配置文件

exe 同级的 `config.json` 为配置文件，可手动修改（改完重新启动生效）：

```json
{
  "musicDir": "F:\\code_c\\musicplayer\\music",
  "lyricsDir": "F:\\code_c\\musicplayer\\lyric",
  "volume": 0.8,
  "mode": "order",
  "lastTrack": "",
  "lastPos": 0
}
```

- `musicDir` / `lyricsDir`：留空则自动使用 exe 同级的 `music` / `lyric`
- `mode`：`order` 顺序、`single` 单曲、`shuffle` 随机
- `lastTrack` / `lastPos`：上次播放的歌曲路径与秒数（程序自动写入）
- 删除 `config.json` 可恢复默认设置

## 七、命令行参数（可选）

```
musicplayer.exe                正常启动并打开播放器窗口
musicplayer.exe --no-window    只启动本地服务，不自动打开窗口（配合 --port 调试用）
musicplayer.exe --port 18000   固定端口（默认自动选择空闲端口）
musicplayer.exe --dir D:\音乐  临时指定音乐文件夹，不写入配置
```

## 八、常见问题

- **双击后没反应**：检查是否有 Edge 或 Chrome；运行日志在 exe 同级的 `musicplayer.log`。也可以手动在浏览器打开日志里打印的地址。
- **某首歌无法播放**：浏览器只支持常见编码（如 MP3、FLAC、WAV、M4A/AAC、OGG）。APE、WMA、DSD 等格式暂不支持，建议先转成 FLAC/MP3。
- **歌词不显示**：确认歌词放进了 `lyric` 文件夹且命名为 `歌名.lrc` 或 `歌手 - 歌名.lrc`，然后点 **刷新**；有「词」角标的歌曲表示已匹配到歌词。
- **杀毒软件提示**：程序会用 PowerShell 调起系统文件夹选择框，属于正常行为。
- **同时开了两个播放器**：两个实例会各用各的端口，建议只保留一个，避免同时写配置文件。

## 九、重新编译

源代码全部在 `src` 目录，编译前先把正在运行的播放器退出，然后在 `src` 目录执行：

```
go build -ldflags "-s -w -H windowsgui" -o ..\musicplayer.exe .
```

仅依赖 Go 标准库，不需要联网下载依赖。
