//go:build windows

package tray

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

var (
	k32               = windows.NewLazySystemDLL("kernel32.dll")
	u32               = windows.NewLazySystemDLL("user32.dll")
	pGetConsoleWindow = k32.NewProc("GetConsoleWindow")
	pGetForeground    = u32.NewProc("GetForegroundWindow")
	pShowWindow       = u32.NewProc("ShowWindow")
	pIsIconic         = u32.NewProc("IsIconic")
	pSetForeground    = u32.NewProc("SetForegroundWindow")

	capturedHWND uintptr
)

const (
	swHide    = 0
	swRestore = 9
)

// Actions holds the callbacks the tray menu will invoke.
type Actions struct {
	Connect    func()
	Disconnect func()
	Quit       func()
}

// Init captures the foreground window handle before the TUI starts.
// Call this from main() as early as possible.
func Init() {
	hwnd, _, _ := pGetConsoleWindow.Call()
	if hwnd == 0 {
		hwnd, _, _ = pGetForeground.Call()
	}
	capturedHWND = hwnd
}

type trayEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message string `json:"message"`
}

type trayCmd struct {
	Action  string `json:"action"`
	Index   int    `json:"index"`
	Title   string `json:"title,omitempty"`
	Enabled bool   `json:"enabled,omitempty"`
	Text    string `json:"text,omitempty"`
}

// menu item indexes
const (
	idxShow       = 0
	idxHide       = 1
	idxConnect    = 2
	idxDisconnect = 3
	idxQuit       = 4
)

// Run spawns the PowerShell tray subprocess (non-blocking). onReady is called
// after the PS1 confirms startup, with hide and show functions.
func Run(onReady func(hide, show func()), actions Actions) {
	hwnd := capturedHWND

	hide := func() {
		if hwnd != 0 {
			pShowWindow.Call(hwnd, swHide)
		}
	}
	show := func() {
		if hwnd != 0 {
			pShowWindow.Call(hwnd, swRestore)
			pSetForeground.Call(hwnd)
		}
	}

	tmpDir, err := os.MkdirTemp("", "netsieve-tray-*")
	if err != nil {
		onReady(hide, show)
		return
	}

	ps1Path := filepath.Join(tmpDir, "tray.ps1")
	icoPath := filepath.Join(tmpDir, "icon.ico")

	if err := os.WriteFile(ps1Path, ps1Script, 0o600); err != nil {
		os.RemoveAll(tmpDir)
		onReady(hide, show)
		return
	}
	if err := os.WriteFile(icoPath, trayIcon(), 0o600); err != nil {
		os.RemoveAll(tmpDir)
		onReady(hide, show)
		return
	}

	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-ExecutionPolicy", "Bypass",
		"-WindowStyle", "Hidden",
		"-InputFormat", "Text",
		"-OutputFormat", "Text",
		"-File", ps1Path,
		"-IconPath", icoPath,
		"-Tooltip", "NetSieve DNS Proxy",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stderr = nil

	stdin, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(tmpDir)
		onReady(hide, show)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		os.RemoveAll(tmpDir)
		onReady(hide, show)
		return
	}

	if err := cmd.Start(); err != nil {
		os.RemoveAll(tmpDir)
		onReady(hide, show)
		return
	}

	sendCmd := func(c trayCmd) {
		data, _ := json.Marshal(c)
		data = append(data, '\n')
		stdin.Write(data)
	}

	var once sync.Once
	killTray := func() {
		once.Do(func() {
			sendCmd(trayCmd{Action: "kill"})
			time.Sleep(300 * time.Millisecond)
			cmd.Process.Kill()
			os.RemoveAll(tmpDir)
		})
	}

	// Read events from PowerShell stdout
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			var evt trayEvent
			if err := json.Unmarshal(scanner.Bytes(), &evt); err != nil {
				continue
			}
			switch evt.Type {
			case "started":
				sendCmd(trayCmd{Action: "add-item", Index: idxShow, Title: "Show", Enabled: true})
				sendCmd(trayCmd{Action: "add-item", Index: idxHide, Title: "Hide", Enabled: true})
				sendCmd(trayCmd{Action: "add-sep"})
				sendCmd(trayCmd{Action: "add-item", Index: idxConnect, Title: "Connect", Enabled: true})
				sendCmd(trayCmd{Action: "add-item", Index: idxDisconnect, Title: "Disconnect", Enabled: true})
				sendCmd(trayCmd{Action: "add-sep"})
				sendCmd(trayCmd{Action: "add-item", Index: idxQuit, Title: "Quit", Enabled: true})
				onReady(hide, show)
			case "click":
				switch evt.Index {
				case idxShow:
					show()
				case idxHide:
					hide()
				case idxConnect:
					if actions.Connect != nil {
						go actions.Connect()
					}
				case idxDisconnect:
					if actions.Disconnect != nil {
						go actions.Disconnect()
					}
				case idxQuit:
					show()
					if actions.Quit != nil {
						go actions.Quit()
					}
				}
			}
		}
		_ = scanner.Err()
		cmd.Wait()
		os.RemoveAll(tmpDir)
	}()

	go watchMinimize(hwnd, hide)

	// Store killTray so Quit() can call it after program.Run() returns.
	globalKill = killTray
}

var globalKill func()

// Quit kills the tray subprocess. Call after the TUI exits.
func Quit() {
	if globalKill != nil {
		globalKill()
	}
}

// Supported returns true on Windows.
func Supported() bool { return true }

func watchMinimize(hwnd uintptr, hide func()) {
	if hwnd == 0 {
		return
	}
	time.Sleep(2 * time.Second)
	wasIconic := false
	for {
		time.Sleep(200 * time.Millisecond)
		iconic, _, _ := pIsIconic.Call(hwnd)
		isIconic := iconic != 0
		if isIconic && !wasIconic {
			hide()
		}
		wasIconic = isIconic
	}
}

// trayIcon generates a minimal 16x16 32bpp ICO.
func trayIcon() []byte {
	const (
		width     = 16
		height    = 16
		imgBytes  = width * height * 4
		maskBytes = height * 4
		dibSize   = 40 + imgBytes + maskBytes
	)

	buf := &bytes.Buffer{}
	w := func(v interface{}) { binary.Write(buf, binary.LittleEndian, v) }

	w(uint16(0)); w(uint16(1)); w(uint16(1))
	w(uint8(width)); w(uint8(height)); w(uint8(0)); w(uint8(0))
	w(uint16(1)); w(uint16(32)); w(uint32(dibSize)); w(uint32(6 + 16))
	w(uint32(40)); w(int32(width)); w(int32(height * 2))
	w(uint16(1)); w(uint16(32)); w(uint32(0)); w(uint32(0))
	w(int32(0)); w(int32(0)); w(uint32(0)); w(uint32(0))

	pixels := makeNIcon(width, height)
	for row := height - 1; row >= 0; row-- {
		for col := 0; col < width; col++ {
			p := pixels[row*width+col]
			buf.Write([]byte{p[2], p[1], p[0], p[3]})
		}
	}
	buf.Write(make([]byte, maskBytes))
	return buf.Bytes()
}

type pixel [4]uint8

func makeNIcon(w, h int) []pixel {
	bg := pixel{0x1a, 0x1a, 0x2e, 0xff}
	fg := pixel{0xff, 0x8c, 0x00, 0xff}
	nShape := [16][16]bool{
		{},
		{},
		{false, false, true, true, false, false, false, false, false, false, true, true},
		{false, false, true, true, true, false, false, false, false, false, true, true},
		{false, false, true, true, true, true, false, false, false, false, true, true},
		{false, false, true, true, false, true, true, false, false, false, true, true},
		{false, false, true, true, false, false, true, true, false, false, true, true},
		{false, false, true, true, false, false, false, true, true, false, true, true},
		{false, false, true, true, false, false, false, false, true, true, true, true},
		{false, false, true, true, false, false, false, false, false, true, true, true},
		{false, false, true, true, false, false, false, false, false, false, true, true},
		{false, false, true, true, false, false, false, false, false, false, true, true},
		{false, false, true, true, false, false, false, false, false, false, true, true},
		{},
		{},
		{},
	}
	pixels := make([]pixel, w*h)
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			if nShape[row][col] {
				pixels[row*w+col] = fg
			} else {
				pixels[row*w+col] = bg
			}
		}
	}
	return pixels
}

// ps1Script is the PowerShell tray script — matches 9router's approach exactly:
// ContextMenuStrip assigned directly to NotifyIcon, items built via IPC.
var ps1Script = []byte(`# NetSieve tray icon for Windows using NotifyIcon
# IPC: stdin JSON commands, stdout JSON events
param([string]$IconPath, [string]$Tooltip)

$ErrorActionPreference = "Stop"

Add-Type @"
using System;
using System.Runtime.InteropServices;

public static class WinDpiAwareness {
  public static IntPtr PerMonitorAwareV2 { get { return new IntPtr(-4); } }
  public static IntPtr PerMonitorAware   { get { return new IntPtr(-3); } }

  [DllImport("user32.dll")]
  public static extern bool SetProcessDpiAwarenessContext(IntPtr value);

  [DllImport("user32.dll")]
  public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr value);

  [DllImport("shcore.dll")]
  public static extern int SetProcessDpiAwareness(int value);

  [DllImport("user32.dll")]
  public static extern bool SetProcessDPIAware();
}
"@

function Enable-HighDpiAwareness {
  $contexts = @(
    [WinDpiAwareness]::PerMonitorAwareV2,
    [WinDpiAwareness]::PerMonitorAware
  )
  foreach ($context in $contexts) {
    try {
      if ([WinDpiAwareness]::SetProcessDpiAwarenessContext($context)) { break }
    } catch {}
  }
  try { [WinDpiAwareness]::SetProcessDpiAwareness(2) | Out-Null } catch {}
  try { [WinDpiAwareness]::SetProcessDPIAware() | Out-Null } catch {}
  foreach ($context in $contexts) {
    try {
      $previous = [WinDpiAwareness]::SetThreadDpiAwarenessContext($context)
      if ($previous -ne [IntPtr]::Zero) { break }
    } catch {}
  }
}

Enable-HighDpiAwareness

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
[Console]::InputEncoding  = [System.Text.Encoding]::UTF8
$OutputEncoding           = [System.Text.Encoding]::UTF8

[System.Windows.Forms.Application]::EnableVisualStyles()
[System.Windows.Forms.Application]::SetCompatibleTextRenderingDefault($false)

$script:notifyIcon = New-Object System.Windows.Forms.NotifyIcon
$script:notifyIcon.Icon    = New-Object System.Drawing.Icon($IconPath)
$script:notifyIcon.Text    = if ($Tooltip.Length -gt 63) { $Tooltip.Substring(0, 63) } else { $Tooltip }
$script:notifyIcon.Visible = $true

$script:menu = New-Object System.Windows.Forms.ContextMenuStrip
$script:notifyIcon.ContextMenuStrip = $script:menu
$script:items = @()

function Write-Event($obj) {
  $json = $obj | ConvertTo-Json -Compress
  [Console]::Out.WriteLine($json)
  [Console]::Out.Flush()
}

function Add-MenuItem($index, $title, $enabled) {
  $item = New-Object System.Windows.Forms.ToolStripMenuItem
  $item.Text    = $title
  $item.Enabled = $enabled
  $idx = $index
  $item.Add_Click({ Write-Event @{ type = "click"; index = $idx } }.GetNewClosure())
  $script:menu.Items.Add($item) | Out-Null
  $script:items += $item
}

function Add-Separator() {
  $script:menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator)) | Out-Null
}

function Update-MenuItem($index, $title, $enabled) {
  if ($index -lt $script:items.Count) {
    $script:items[$index].Text    = $title
    $script:items[$index].Enabled = $enabled
  }
}

function Set-Tooltip($text) {
  if ($text.Length -gt 63) { $text = $text.Substring(0, 63) }
  $script:notifyIcon.Text = $text
}

$script:timer          = New-Object System.Windows.Forms.Timer
$script:timer.Interval = 100
$script:timer.Add_Tick({
  try {
    while ([Console]::In.Peek() -ne -1) {
      $line = [Console]::In.ReadLine()
      if ([string]::IsNullOrWhiteSpace($line)) { continue }
      $cmd = $line | ConvertFrom-Json
      switch ($cmd.action) {
        "add-item"    { Add-MenuItem $cmd.index $cmd.title $cmd.enabled }
        "add-sep"     { Add-Separator }
        "update-item" { Update-MenuItem $cmd.index $cmd.title $cmd.enabled }
        "set-tooltip" { Set-Tooltip $cmd.text }
        "kill"        {
          $script:notifyIcon.Visible = $false
          $script:notifyIcon.Dispose()
          $script:timer.Stop()
          [System.Windows.Forms.Application]::Exit()
        }
      }
    }
  } catch {
    Write-Event @{ type = "error"; message = $_.Exception.Message }
  }
})
$script:timer.Start()

Write-Event @{ type = "started" }
[System.Windows.Forms.Application]::Run()
`)
