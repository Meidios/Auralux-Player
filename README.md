# Auralux Player

[简体中文](#简体中文) · [English](#english)

## 简体中文

Auralux Player 是一款面向声音设计师和音乐制作人的 Windows x64 音频播放器。把一组音效或混音拖入播放列表，就能在试听时同时观察波形、频谱、响度和立体声声场。当前源码版本为 **2.0.2**。

播放器使用 Go 与 Win32，仪表、文件信息和播放控制已接入 Direct2D / DirectWrite。响度历史曲线、频谱轮廓与峰值标记、声场网格使用 Direct2D 抗锯齿绘制，保留 GDI 回退。New 新建列表，Add 添加音频。单击选择后检查文件信息，双击播放。Tab 或 Shift+Tab 移动焦点，Enter 执行，Esc 退出。左上角按钮可收起或展开播放列表与文件信息，重启后保留状态。右侧仪表与声场始终显示，可拖动分隔条调整宽度。在仪表上方用 IN 选择监听输入，用 OUT 选择播放设备。拖动波形下方的分隔条调整高度，双击单条分隔线恢复该区域，点击右上角设置齿轮，在「常规」选择「恢复默认布局」后保存。

主窗口的按钮、播放列表下拉菜单和侧栏跟随 Windows 动画设置。关闭动画后，按钮仍有悬停、按下和选中反馈。键盘操作、拖动和仪表读数即时响应。将鼠标停在灰显的播放或设备按钮上可查看原因。音频引擎启动失败时，点击波形上方的 Retry… 查看详情并重试。

点击齿轮打开设置，在「常规」选择深色或浅色主题（保存后生效）、切换语言（下次启动时生效），在「更新」查看版本记录、检查更新或更改启动检查。主题、语言、布局恢复和启动检查统一保存，取消不生效。按 F1 直接打开「使用帮助」。使用 Tab 和 Shift+Tab 移动焦点，Enter 执行当前按钮，Esc 关闭。主窗口通过 Windows MSAA 提供控件名称、快捷键、焦点和选中状态。启动时若找不到原输出设备，播放器会显示临时使用的输出，保留原设备偏好。可点击 OUT 重新选择。

在列表中用 Ctrl 或 Shift 单击多选。拖动单个文件时，松开鼠标才会排序，Esc 取消。拖到播放器窗口外可复制所选文件到其他应用。Tab 切入列表后，上下键选曲，按住 Shift 扩展选择，Enter 播放，Shift+F10 打开右键菜单。Ctrl+A 全选，Ctrl+C 复制文件。离线文件恢复到原路径后可双击重试。

### 试听与分析

- **连续试听：** 支持多播放列表、列表内排序，以及将选中的文件拖到其他应用。播放器会先预缓冲下一条音频，再切换播放流；新流启动时不加淡入，保留打击声等素材的起始瞬态。
- **频率与空间：** 在双声道波形中定位，结合 FFT 频谱与声谱图查看频率成分随时间的变化。声场图和相位相关度可用于检查立体声宽度及声道间的相位关系。
- **电平与响度：** 查看 Sample Peak（dBFS）、True Peak（dBTP）、VU、瞬时 / 短时 / 积分响度（LUFS）和响度范围（LRA）。可切换到实时输入进行分析。
- **格式与设备：** 支持 WAV、AIFF、MP3、Ogg Vorbis、FLAC 和 Opus；AAC、M4A、WMA 的支持取决于系统解码器。可选择 Windows 系统输出或兼容设备的 ASIO 驱动。

### 安装、帮助与升级

从 [2.0.2 发布页](https://github.com/Meidios/Auralux-Player/releases/tag/v2.0.2) 下载 Windows x64 安装包，或按下方步骤从源码构建。播放音量首次启动时为 100%，之后会记住上次的音量和静音状态。菜单、帮助和更新窗口会随播放器切换深浅色主题。

2.0 安装包需要管理员权限，首次安装默认使用 `C:\Program Files\Auralux Player`，可以在向导中更改目录。完成页可选择是否运行播放器。安装版将设置和播放列表保存在当前用户的 `%LOCALAPPDATA%\AuraluxPlayer\runtime\config`。如需从便携版迁移，先退出播放器，再选择原 EXE 所在目录。首次创建用户配置时会复制该目录下的旧配置。已有完整的 `runtime` 可以离线使用，否则首次启动会下载音频运行库。

仪表、播放控件、文件信息和状态提示固定使用英文。菜单、帮助和更新等对话框默认跟随 Windows 显示语言，支持简体中文、繁體中文和 English；其他语言回退到英文。在右上角「设置 → 常规」中选择语言并保存，重新打开播放器后生效。安装完成页可以选择打开 Windows 默认应用设置，为需要的音频格式指定播放器。跳过会保留原来的默认应用。

在「设置 → 关于」访问 [MEIDIOS 官网](https://www.meidios.cc/) 和 [GitHub 项目](https://github.com/Meidios/Auralux-Player)。按 F1 打开使用帮助。「更新」可查看离线更新记录。自 2.0.1 起，播放器会同时检查 GitHub 和腾讯云 COS 的 2.x 正式版，验证清单签名后选择较新版本。两源同版同包时优先从 COS 下载，失败后可自动切换到 GitHub。

首次安装保留安装向导。从 2.0.2 发起更新时，点击齿轮左侧的提示查看版本说明。确认一次后，播放器会验证安装包、保存播放列表和布局、停止播放和分析，在原目录安装并自动重启。Windows 可能要求管理员授权。下载过程中可以取消。下载目录中已有的安装包通过校验后会复制到应用缓存，原件保持不变。从更早版本发起升级时仍使用旧版的操作流程。

### 从源码构建

在 Windows 10/11 x64 上安装 [Go 1.23 或更高版本](https://go.dev/dl/)，确保 PowerShell 可用。在仓库根目录运行：

```powershell
.\Build_Windows_x64.bat
.\AuraluxPlayer.exe
```

构建脚本会在仓库根目录生成 EXE，并将 `Auralux.ico` 嵌入程序。首次启动请使用可写目录：播放器会从 Un4seen 官方服务器下载缺少的 64 位 BASS 运行库，存放在 EXE 旁的 `runtime\` 目录。编译和默认测试不需要这些 DLL；离线播放前请预先准备好运行库。

**生成安装包：** 安装 Inno Setup 6.5 或更高的 6.x 版本后运行 `.\Build_Setup.ps1`。脚本会校验安装包的 SHA-256，并将摘要打印到终端。安装包保存在 `dist\`。参见[发布说明](docs/packaging.md)。

**运行测试：** `go test -count=1 ./...`。设置 `AURALUX_AUDIO_SMOKE=1` 后会使用本机 BASS 和 Windows 音频输出。设置 `AURALUX_PREVIEW_DIR` 到已有目录后，整窗渲染测试会输出五档 DPI 预览图。

在 source 目录设置 `AURALUX_TIMING=1` 并运行 `go test -v -count=1 -run '^TestWorkspaceTiming$' .`，可用合成音频和静音系统输出测量空闲、播放及最小化的更新开销。额外设置 `AURALUX_PANEL_TIMING=1` 可逐面板测量。额外设置 `AURALUX_TIMING_GDI=1` 可在计时测试中强制 GDI 回退。结果采用隐藏窗口与内存 DC，不包含桌面合成。

播放器源码使用 [MIT 许可证](LICENSE)。BASS 及其扩展使用各自的许可，未随源码分发；详见[第三方说明](THIRD_PARTY_NOTICES.md)。

## English

Auralux Player is a Windows x64 audio player for sound designers and music producers. Drop a set of sound effects or mixes into a playlist to audition them while watching their waveforms, spectra, loudness and stereo image. The source version is **2.0.2**.

The player uses Direct2D and DirectWrite for the meters, inspector and transport. Direct2D also antialiases loudness history, spectrum contours and peak markers, and stereo field grids. GDI remains available as a fallback. New creates a playlist and Add opens files. Select a file to inspect it or double-click to play. Use Tab or Shift+Tab to move focus, Enter to activate and Esc to dismiss. Use the top-left button to show or hide the library and inspector. The player remembers this choice on restart. The meters and stereo field stay visible on the right. Use IN and OUT above the meters to select the monitoring input and playback device. Drag the divider to adjust their width. Double-click a divider to reset its section or restore the whole layout in Settings > General and save.

Buttons, the playlist dropdown and the left panel follow the Windows animation setting. With animations off, hover, press and selection states change instantly. Keyboard actions, dragging and meter readings stay immediate. Hover over a disabled transport or device button to see why it is unavailable. If audio startup fails, choose Retry… above the waveform to review the error and try again.

Use the gear in the upper right to open Settings. General includes the dark or light theme (applied on save), language (applied at next launch) and layout reset. Updates includes version history, manual checks and the startup preference. Save applies pending changes. F1 goes directly to the user guide. Use Tab or Shift+Tab to move focus, Enter to activate the focused button and Esc to close. The workspace exposes control names, shortcuts, focus and toggle states through Windows MSAA. If the saved output is missing on startup, the player shows the temporary output and keeps your preference. Use OUT to choose a different device.

Ctrl-click or Shift-click to select multiple files. Drag a single file and release to reorder, or press Esc to cancel. Drag outside the player to copy the selection to another app. Tab to the list, then use Up or Down to select and Shift to extend. Enter plays the selection and Shift+F10 opens its context menu. Ctrl+A selects all and Ctrl+C copies files. Restore an offline file to its original path and double-click to retry.

### Auditioning and analysis

- **Audition a sequence:** Organize files in multiple playlists, reorder them, or drag selected files into another application. The player prebuffers the next sound before switching streams and starts it without a fade-in, preserving the attack of percussive material.
- **Inspect frequency and phase:** Seek in the stereo waveform, use the FFT spectrum and spectrogram to examine how frequency content changes over time, and check stereo width and phase relationships with the stereo scope and correlation meter.
- **Measure levels and loudness:** Read sample peak (dBFS), true peak (dBTP), VU, momentary, short-term and integrated loudness (LUFS), and loudness range (LRA). Switch the analyzer to a live input to meter an incoming signal.
- **Choose a format and output:** Play WAV, AIFF, MP3, Ogg Vorbis, FLAC and Opus. AAC, M4A and WMA support depends on the system codecs. Use Windows audio output or the ASIO driver for a compatible device.

### Installation, help and updates

Download the Windows x64 installer from the [2.0.2 release page](https://github.com/Meidios/Auralux-Player/releases/tag/v2.0.2), or build it from source using the steps below. Playback starts at 100% volume and remembers the last level and mute state. Menus, Help and update dialogs follow the light or dark theme selected in the player.

The 2.0 installer requires administrator approval. A fresh installation defaults to `C:\Program Files\Auralux Player`. You can change the folder and choose whether to launch the player on the final page. The installed player keeps settings and playlists in `%LOCALAPPDATA%\AuraluxPlayer\runtime\config`. To migrate a portable copy, close it and select its EXE folder in the wizard. A new user profile imports that folder's settings on first launch. A complete `runtime` folder supports offline playback. Otherwise the player downloads the audio libraries on first launch.

Meters, playback controls, file information and status messages stay in English. Menus and dialogs, including Help and Updates, follow your Windows display language and fall back to English. Choose a language in **Settings > General**, save, then reopen the player. On the final setup page you may also open Windows Default Apps to choose the audio formats to associate. Leaving this option unchecked preserves existing defaults.

Open **Settings > About** for the [MEIDIOS website](https://www.meidios.cc/) and [GitHub project](https://github.com/Meidios/Auralux-Player). Press F1 for the guide. **Updates** includes offline release notes. Since 2.0.1, Auralux checks GitHub and Tencent COS for signed 2.x stable releases and selects the newer verified version. When both sources agree on the installer, downloads start with COS and retry on GitHub if needed.

First-time setup uses the wizard. Starting with 2.0.2, open the update notice next to Settings to review the release notes. Confirm once to verify the installer, save your playlists and layout, stop playback and analysis, install in place and restart. Windows may request administrator approval. You can cancel the download. A matching installer in Downloads is copied into the app cache after verification. The original stays untouched. Updates initiated by an older player still follow that version's prompts.

### Build from source

On Windows 10/11 x64, install [Go 1.23 or later](https://go.dev/dl/) and make sure Windows PowerShell is available. From the repository root, run:

```powershell
.\Build_Windows_x64.bat
.\AuraluxPlayer.exe
```

The build script writes the EXE to the repository root and embeds `Auralux.ico`. Start the player from a writable directory: on first launch it downloads missing 64-bit BASS libraries from Un4seen into `runtime\` beside the EXE. The build and default tests do not need these DLLs. For offline playback, provision the runtime libraries beforehand.

**Build the installer:** Install Inno Setup 6.5 or a newer 6.x version and run `.\Build_Setup.ps1`. The script verifies the installer copy with SHA-256 and prints the digest. The installer is saved in `dist\`. See the [packaging notes](docs/packaging.md).

**Run the tests** with `go test -count=1 ./...`. Set `AURALUX_AUDIO_SMOKE=1` to exercise local BASS and Windows audio output. Set `AURALUX_PREVIEW_DIR` to an existing directory to export five DPI previews during the workspace rendering test.

From the source directory, set `AURALUX_TIMING=1` and run `go test -v -count=1 -run '^TestWorkspaceTiming$' .` for idle, playback and minimized timings using synthetic audio and muted system playback. Set `AURALUX_PANEL_TIMING=1` as well for per-panel timings. Use `AURALUX_TIMING_GDI=1` to force GDI fallback in the timing test. The hidden window and memory DCs exclude desktop presentation.

The player source is [MIT-licensed](LICENSE). BASS and its add-ons have separate licences and are not distributed with the source. See the [third-party notices](THIRD_PARTY_NOTICES.md).
