# End-to-end UI smoke test for GoVNC.exe against the demo mock VNC server.
# Requires Windows PowerShell 5.1+ and an interactive desktop session.
# Usage:  powershell -NoProfile -ExecutionPolicy Bypass -File tests\ui-smoke.ps1
param(
    [string]$Exe = (Join-Path $PSScriptRoot '..\dist\GoVNC.exe'),
    [string]$MockExe = (Join-Path $PSScriptRoot 'bin\GoVncMockServer.exe')
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
Add-Type @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;

public sealed class UiWinInfo {
    public IntPtr Hwnd;
    public string Class;
    public string Text;
    public int X, Y, W, H;
    public bool Visible;
    public override string ToString() { return Class + " | " + Text + " | " + X + "," + Y + " " + W + "x" + H + " | visible=" + Visible; }
}

public static class UiNative {
    private delegate bool EnumProc(IntPtr hWnd, IntPtr lParam);
    [StructLayout(LayoutKind.Sequential)] private struct RECT { public int Left, Top, Right, Bottom; }
    [StructLayout(LayoutKind.Sequential)] private struct POINT { public int X, Y; }
    [DllImport("user32.dll")] private static extern bool EnumChildWindows(IntPtr parent, EnumProc cb, IntPtr lParam);
    [DllImport("user32.dll")] private static extern bool EnumWindows(EnumProc cb, IntPtr lParam);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetClassName(IntPtr hWnd, StringBuilder sb, int max);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetWindowText(IntPtr hWnd, StringBuilder sb, int max);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetWindowTextLength(IntPtr hWnd);
    [DllImport("user32.dll")] private static extern bool GetWindowRect(IntPtr hWnd, out RECT rect);
    [DllImport("user32.dll")] private static extern bool GetClientRect(IntPtr hWnd, out RECT rect);
    [DllImport("user32.dll")] private static extern bool IsWindowVisible(IntPtr hWnd);
    [DllImport("user32.dll")] public static extern IntPtr GetParent(IntPtr hWnd);
    [DllImport("user32.dll")] private static extern int GetWindowLong(IntPtr hWnd, int index);
    [DllImport("user32.dll")] private static extern int GetScrollPos(IntPtr hWnd, int bar);
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint pid);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern IntPtr SendMessage(IntPtr hWnd, int msg, IntPtr wParam, string lParam);
    [DllImport("user32.dll")] private static extern bool PostMessage(IntPtr hWnd, int msg, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll")] private static extern uint MapVirtualKey(uint code, uint mapType);
    [DllImport("user32.dll")] private static extern bool ClientToScreen(IntPtr hWnd, ref POINT pt);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();

    private const int WM_SETTEXT = 0x000C;
    private const int BM_CLICK = 0x00F5;
    private const int WM_KEYDOWN = 0x0100;
    private const int WM_KEYUP = 0x0101;
    private const int WM_MOUSEMOVE = 0x0200;
    private const int WM_LBUTTONDOWN = 0x0201;
    private const int WM_LBUTTONUP = 0x0202;
    private const int WM_MOUSEWHEEL = 0x020A;

    private static UiWinInfo Describe(IntPtr hwnd) {
        UiWinInfo info = new UiWinInfo();
        info.Hwnd = hwnd;
        StringBuilder cls = new StringBuilder(256);
        GetClassName(hwnd, cls, cls.Capacity);
        info.Class = cls.ToString();
        StringBuilder text = new StringBuilder(GetWindowTextLength(hwnd) + 2);
        GetWindowText(hwnd, text, text.Capacity);
        info.Text = text.ToString();
        RECT r;
        GetWindowRect(hwnd, out r);
        info.X = r.Left; info.Y = r.Top; info.W = r.Right - r.Left; info.H = r.Bottom - r.Top;
        info.Visible = IsWindowVisible(hwnd);
        return info;
    }

    public static List<UiWinInfo> Children(IntPtr parent) {
        List<UiWinInfo> list = new List<UiWinInfo>();
        EnumChildWindows(parent, delegate(IntPtr h, IntPtr l) { list.Add(Describe(h)); return true; }, IntPtr.Zero);
        return list;
    }

    public static List<UiWinInfo> TopWindows(int pid) {
        List<UiWinInfo> list = new List<UiWinInfo>();
        EnumWindows(delegate(IntPtr h, IntPtr l) {
            uint owner;
            GetWindowThreadProcessId(h, out owner);
            if ((int)owner == pid) list.Add(Describe(h));
            return true;
        }, IntPtr.Zero);
        return list;
    }

    public static void SetText(IntPtr hwnd, string text) {
        SendMessage(hwnd, WM_SETTEXT, IntPtr.Zero, text);
    }

    public static void Click(IntPtr hwnd) {
        PostMessage(hwnd, BM_CLICK, IntPtr.Zero, IntPtr.Zero);
    }

    public static void Key(IntPtr hwnd, int vk, bool down) {
        uint scan = MapVirtualKey((uint)vk, 0);
        long lp = 1L | ((long)(uint)(scan & 0xFF) << 16);
        if (!down) lp |= (1L << 30) | (1L << 31);
        PostMessage(hwnd, down ? WM_KEYDOWN : WM_KEYUP, (IntPtr)vk, (IntPtr)lp);
    }

    public static void Mouse(IntPtr hwnd, int msg, int buttons, int x, int y) {
        long lp = ((long)(uint)(y & 0xFFFF) << 16) | (long)(uint)(x & 0xFFFF);
        PostMessage(hwnd, msg, (IntPtr)buttons, (IntPtr)lp);
    }

    public static void Wheel(IntPtr hwnd, int delta, int clientX, int clientY) {
        POINT pt = new POINT(); pt.X = clientX; pt.Y = clientY;
        ClientToScreen(hwnd, ref pt);
        long wparam = ((long)(uint)(delta & 0xFFFF) << 16);
        long lparam = ((long)(uint)(pt.Y & 0xFFFF) << 16) | (long)(uint)(pt.X & 0xFFFF);
        PostMessage(hwnd, WM_MOUSEWHEEL, (IntPtr)wparam, (IntPtr)lparam);
    }

    public static int[] ClientSize(IntPtr hwnd) {
        RECT r;
        GetClientRect(hwnd, out r);
        return new int[] { r.Right - r.Left, r.Bottom - r.Top };
    }

    public static bool HasScrollBars(IntPtr hwnd) {
        int style = GetWindowLong(hwnd, -16);
        return (style & 0x00300000) != 0;
    }

    public static void VerticalScroll(IntPtr hwnd, int command) {
        PostMessage(hwnd, 0x0115, (IntPtr)command, IntPtr.Zero); // WM_VSCROLL
    }

    public static int VerticalScrollPosition(IntPtr hwnd) {
        return GetScrollPos(hwnd, 1); // SB_VERT
    }

    public static string WindowText(IntPtr hwnd) {
        StringBuilder text = new StringBuilder(GetWindowTextLength(hwnd) + 2);
        GetWindowText(hwnd, text, text.Capacity);
        return text.ToString();
    }

    // Finds the visible ToolStripDropDown popup opened by the Tools menu.
    public static IntPtr Popup(IntPtr mainWindow, int pid) {
        IntPtr found = IntPtr.Zero;
        EnumWindows(delegate(IntPtr h, IntPtr l) {
            uint owner;
            GetWindowThreadProcessId(h, out owner);
            if ((int)owner != pid || h == mainWindow || !IsWindowVisible(h)) return true;
            StringBuilder cls = new StringBuilder(256);
            GetClassName(h, cls, cls.Capacity);
            if (!cls.ToString().StartsWith("WindowsForms10.Window.")) return true;
            if (WindowText(h).Length != 0) return true;
            found = h;
            return false;
        }, IntPtr.Zero);
        return found;
    }
}
'@

[UiNative]::SetProcessDPIAware() | Out-Null

$artifacts = Join-Path $PSScriptRoot '..\artifacts'
New-Item -ItemType Directory -Force $artifacts | Out-Null
$artifacts = (Resolve-Path $artifacts).Path
$Exe = (Resolve-Path $Exe).Path
$MockExe = (Resolve-Path $MockExe).Path
$captureScript = Join-Path $PSScriptRoot '..\tools\capture-window.ps1'

$script:passed = 0
$script:failed = 0
$script:procs = @()

function Get-TestCertSha256 {
    # tests\TestCert.cs is generated locally and git-ignored; read the current fingerprint.
    $certFile = Join-Path $PSScriptRoot 'TestCert.cs'
    if (-not (Test-Path $certFile)) { throw 'tests\TestCert.cs is missing; run build.ps1 -Tests first.' }
    $match = Select-String -Path $certFile -Pattern 'public const string Sha256 = "([0-9A-Fa-f]{64})"' | Select-Object -First 1
    if ($null -eq $match) { throw 'Could not read Sha256 from tests\TestCert.cs.' }
    return $match.Matches[0].Groups[1].Value.ToUpperInvariant()
}

$testCertSha256 = Get-TestCertSha256

function Assert([bool]$condition, [string]$message) {
    if (-not $condition) { throw "Assertion failed: $message" }
}

function Wait-Until([scriptblock]$condition, [int]$timeoutMs = 6000, [string]$what = 'condition') {
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        $ok = & $condition
        if ($ok) { return }
        if ($sw.ElapsedMilliseconds -gt $timeoutMs) { throw "Timed out waiting for $what" }
        Start-Sleep -Milliseconds 50
    }
}

function Start-Mock([int]$port, [string]$security, [string]$password, [int]$width = 1024, [int]$height = 640, [string]$clipboard = '', [string]$username = '', [string]$vencryptSubtypes = '', [int]$dropAfterMs = 0) {
    $log = Join-Path $artifacts "ui-mock-$port.log"
    $err = Join-Path $artifacts "ui-mock-$port.err.log"
    Remove-Item $log, $err -ErrorAction SilentlyContinue
    $arguments = @('--port', "$port", '--width', "$width", '--height', "$height", '--security', $security)
    if ($password) { $arguments += @('--password', $password) }
    if ($clipboard) { $arguments += @('--clipboard', $clipboard) }
    if ($username) { $arguments += @('--username', $username) }
    if ($vencryptSubtypes) { $arguments += @('--vencrypt-subtypes', $vencryptSubtypes) }
    if ($dropAfterMs -gt 0) { $arguments += @('--drop-after', "$dropAfterMs") }
    $p = Start-Process -FilePath $MockExe -ArgumentList $arguments -PassThru -WindowStyle Hidden -RedirectStandardOutput $log -RedirectStandardError $err
    $script:procs += $p
    Wait-Until { (Test-Path $log) -and [bool](Select-String -Path $log -Pattern 'LISTENING' -Quiet -ErrorAction SilentlyContinue) } 5000 'mock server listening'
    return [pscustomobject]@{ Process = $p; Log = $log; Err = $err; Port = $port }
}

function Start-App([string[]]$arguments = @(), [hashtable]$env = @{}) {
    $saved = @{}
    foreach ($key in $env.Keys) { $saved[$key] = [Environment]::GetEnvironmentVariable($key, 'Process'); [Environment]::SetEnvironmentVariable($key, $env[$key], 'Process') }
    try {
        if ($arguments.Count -gt 0) { $p = Start-Process -FilePath $Exe -ArgumentList $arguments -PassThru }
        else { $p = Start-Process -FilePath $Exe -PassThru }
    }
    finally {
        foreach ($key in $saved.Keys) { [Environment]::SetEnvironmentVariable($key, $saved[$key], 'Process') }
    }
    $script:procs += $p
    Wait-Until { $p.Refresh(); (-not $p.HasExited) -and ($p.MainWindowHandle -ne [IntPtr]::Zero) } 5000 'GoVNC window'
    Start-Sleep -Milliseconds 250
    return $p
}

function Stop-ProcessSafe($process) {
    if ($null -eq $process) { return }
    try { $process.Refresh(); if (-not $process.HasExited) { Stop-Process -Id $process.Id -Force -ErrorAction SilentlyContinue } } catch { }
}

function Get-LogText($mock) {
    if (-not (Test-Path $mock.Log)) { return '' }
    return [string](Get-Content -Path $mock.Log -Raw -ErrorAction SilentlyContinue)
}

function Get-Controls($hwnd) {
    return @([UiNative]::Children($hwnd))
}

function Get-Buttons($hwnd) {
    return @(Get-Controls $hwnd | Where-Object { $_.Class -like '*BUTTON*' })
}

function Get-Button($hwnd, [string]$text) {
    $button = Get-Buttons $hwnd | Where-Object { $_.Text -eq $text } | Select-Object -First 1
    if ($null -eq $button) {
        $names = (Get-Buttons $hwnd | ForEach-Object { $_.Text }) -join ' | '
        throw "Button '$text' not found. Buttons: $names"
    }
    return $button
}

function Get-StatusText($hwnd) {
    $status = Get-Controls $hwnd | Where-Object { $_.Class -like '*STATIC*' -and $_.Text -match '^(Not connected|Disconnected|Connecting|Reconnecting|Connected|Authentication failed|Connection failed)' } | Sort-Object Y -Descending | Select-Object -First 1
    if ($null -eq $status) { return '' }
    return $status.Text
}

function Get-InfoText($hwnd) {
    $label = Get-Controls $hwnd | Where-Object { $_.Class -like '*STATIC*' -and $_.Text -match '(fps|KB/s|VIEW ONLY)' } | Select-Object -First 1
    if ($null -eq $label) { return '' }
    return $label.Text
}

function Get-WindowTitle($hwnd) {
    return [UiNative]::WindowText($hwnd)
}

function Get-ConnectionCount($mock) {
    return ([regex]::Matches((Get-LogText $mock), 'CLIENT connected#')).Count
}

function Get-ToolsButton($hwnd) {
    $button = Get-Buttons $hwnd | Where-Object { $_.Text -like 'Tools*' } | Select-Object -First 1
    if ($null -eq $button) {
        $names = (Get-Buttons $hwnd | ForEach-Object { $_.Text }) -join ' | '
        throw "Tools button not found. Buttons: $names"
    }
    return $button
}

# Opens Tools and activates the Nth enabled menu item (1-based, separators skipped)
# by posting Down/Enter to the ToolStripDropDown window. A negative number N
# presses Up |N| times instead (used to reach items near the bottom, past the
# Send keys submenu).
function Invoke-ToolsItem([int]$processId, [IntPtr]$mainHwnd, [int]$itemNumber, [switch]$NoCloseWait) {
    $tools = Get-ToolsButton $mainHwnd
    [UiNative]::Click($tools.Hwnd)
    Wait-Until { [UiNative]::Popup($mainHwnd, $processId) -ne [IntPtr]::Zero } 2500 'Tools menu popup'
    $popup = [UiNative]::Popup($mainHwnd, $processId)
    # Let the popup finish activating before posting synthetic navigation keys.
    Start-Sleep -Milliseconds 220
    $vk = 0x28
    $presses = $itemNumber
    if ($itemNumber -lt 0) { $vk = 0x26; $presses = -$itemNumber }
    for ($i = 0; $i -lt $presses; $i++) {
        [UiNative]::Key($popup, $vk, $true)   # Down or Up
        [UiNative]::Key($popup, $vk, $false)
        Start-Sleep -Milliseconds 120
    }
    Start-Sleep -Milliseconds 120
    [UiNative]::Key($popup, 0x0D, $true)       # Enter
    [UiNative]::Key($popup, 0x0D, $false)
    if (-not $NoCloseWait) {
        Wait-Until { [UiNative]::Popup($mainHwnd, $processId) -eq [IntPtr]::Zero } 3000 'Tools menu closed'
    }
    Start-Sleep -Milliseconds 150
}

function Get-Edits($hwnd) {
    $edits = @(Get-Controls $hwnd | Where-Object { $_.Class -like '*EDIT*' } | Sort-Object X)
    return $edits
}

function Get-ViewWindow($hwnd) {
    # The remote view is the largest panel that is not the direct root layout panel.
    $panels = @(Get-Controls $hwnd | Where-Object {
        $_.Class -like '*WindowsForms10.Window*' -and $_.W -gt 200 -and $_.H -gt 150 -and
        ([UiNative]::GetParent($_.Hwnd) -ne $hwnd)
    } | Sort-Object { $_.W * $_.H } -Descending)
    if ($panels.Count -eq 0) { throw 'Remote view window not found' }
    return $panels[0]
}

function Get-TopWindow([int]$processId, [string]$title) {
    $w = [UiNative]::TopWindows($processId) | Where-Object { $_.Text -eq $title -and $_.Visible } | Select-Object -First 1
    return $w
}

function Wait-Dialog([int]$processId, [string]$title) {
    Wait-Until { $null -ne (Get-TopWindow $processId $title) } 6000 "dialog '$title'"
    return (Get-TopWindow $processId $title)
}

function Capture($appProcess, [string]$name) {
    $out = Join-Path $artifacts $name
    $result = & powershell -NoProfile -ExecutionPolicy Bypass -File $captureScript -ProcessName GoVNC -ProcessId $appProcess.Id -OutPath $out
    if ($LASTEXITCODE -ne 0) { throw "Screenshot capture failed: $result" }
    return $out
}

function Test-Case([string]$name, [scriptblock]$body) {
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    try {
        & $body
        $script:passed++
        Write-Output ("PASS  {0} ({1} ms)" -f $name, $sw.ElapsedMilliseconds)
    }
    catch {
        $script:failed++
        Write-Output ("FAIL  {0} ({1} ms)" -f $name, $sw.ElapsedMilliseconds)
        Write-Output ("      " + $_.Exception.Message)
    }
}

# ======================================================================
# Test 1: connect from the toolbar, password prompt, failed retry, input
# ======================================================================
Test-Case 'Toolbar connect, password prompt + retry, input events, disconnect' {
    $mock = Start-Mock 5921 'vnc' 'secret'
    $app = Start-App
    try {
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -eq 'Not connected' } 3000 'initial status'
        Capture $app 'ui-01-empty.png' | Out-Null

        $edits = Get-Edits $main
        Assert ($edits.Count -ge 3) ("expected 3 edit controls, got " + $edits.Count)
        [UiNative]::SetText($edits[0].Hwnd, '127.0.0.1')
        [UiNative]::SetText($edits[1].Hwnd, '5921')
        [UiNative]::SetText($edits[2].Hwnd, '')
        [UiNative]::Click((Get-Button $main 'Connect').Hwnd)

        # First dialog: password required. Enter a wrong password.
        $dialog = Wait-Dialog $app.Id 'GoVNC - VNC password'
        $dialogEdit = @(Get-Edits $dialog.Hwnd)[0]
        [UiNative]::SetText($dialogEdit.Hwnd, 'wrong')
        [UiNative]::Click((Get-Button $dialog.Hwnd 'OK').Hwnd)

        # Second dialog: authentication failed, retry with the correct password.
        $retryDialog = Wait-Dialog $app.Id 'GoVNC - Authentication failed'
        $retryEdit = @(Get-Edits $retryDialog.Hwnd)[0]
        [UiNative]::SetText($retryEdit.Hwnd, 'secret')
        [UiNative]::Click((Get-Button $retryDialog.Hwnd 'OK').Hwnd)

        Wait-Until { (Get-LogText $mock) -match 'AUTH ok' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 6000 'authenticated frame'
        Wait-Until { (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5921' } 4000 'connected status'
        Start-Sleep -Milliseconds 350
        Assert ((Get-LogText $mock) -match 'AUTH failed') 'first password attempt should have failed at the server'
        Assert ((Get-LogText $mock) -match 'CLIENT chose security 2') 'client should select VNC authentication'
        Capture $app 'ui-02-connected.png' | Out-Null

        # ---- keyboard input through the actual view window ----
        $view = Get-ViewWindow $main
        $viewSize = [UiNative]::ClientSize($view.Hwnd)
        Assert ($viewSize[0] -gt 400 -and $viewSize[1] -gt 200) ("unexpected view size " + $viewSize[0] + "x" + $viewSize[1])

        [UiNative]::Key($view.Hwnd, 0x41, $true)   # A
        [UiNative]::Key($view.Hwnd, 0x41, $false)
        [UiNative]::Key($view.Hwnd, 0x0D, $true)   # Enter
        [UiNative]::Key($view.Hwnd, 0x0D, $false)
        [UiNative]::Key($view.Hwnd, 0x09, $true)   # Tab
        [UiNative]::Key($view.Hwnd, 0x09, $false)
        [UiNative]::Key($view.Hwnd, 0x25, $true)   # Left arrow
        [UiNative]::Key($view.Hwnd, 0x25, $false)

        Wait-Until { (Get-LogText $mock) -match 'KEY down=0 keysym=0x0000ff51' } 4000 'key events at server'
        $logText = Get-LogText $mock
        Assert ($logText -match 'KEY down=1 keysym=0x000000(61|41)') 'letter A down should send the 'a'/'A' keysym'
        Assert ($logText -match 'KEY down=0 keysym=0x000000(61|41)') 'letter A up should release the same keysym'
        Assert ($logText -match 'KEY down=1 keysym=0x0000ff0d') 'Enter down should send 0xff0d'
        Assert ($logText -match 'KEY down=1 keysym=0x0000ff09') 'Tab down should send 0xff09'
        Assert ($logText -match 'KEY down=1 keysym=0x0000ff51') 'Left arrow should send 0xff51'

        # ---- mouse input at the centre of the view (fit mode -> remote centre) ----
        $cx = [int]($viewSize[0] / 2)
        $cy = [int]($viewSize[1] / 2)
        [UiNative]::Mouse($view.Hwnd, 0x0200, 0, $cx, $cy)
        Start-Sleep -Milliseconds 80
        [UiNative]::Mouse($view.Hwnd, 0x0201, 1, $cx, $cy)
        Start-Sleep -Milliseconds 80
        [UiNative]::Mouse($view.Hwnd, 0x0202, 0, $cx, $cy)
        Start-Sleep -Milliseconds 80
        [UiNative]::Wheel($view.Hwnd, 120, $cx, $cy)
        Start-Sleep -Milliseconds 100
        $wheelDown = [UiNative]::Wheel($view.Hwnd, -120, $cx, $cy)

        Wait-Until { (Get-LogText $mock) -match 'POINTER mask=16 ' } 4000 'wheel down pointer event'
        $logText = Get-LogText $mock
        Assert ($logText -match 'POINTER mask=1 x=(\d+) y=(\d+)') 'left button down event missing'
        Assert ($logText -match 'POINTER mask=8 x=(\d+) y=(\d+)') 'wheel-up button event missing'
        Assert ($logText -match 'POINTER mask=16 x=(\d+) y=(\d+)') 'wheel-down button event missing'
        $leftMatch = [regex]::Match($logText, 'POINTER mask=1 x=(\d+) y=(\d+)')
        $rx = [int]$leftMatch.Groups[1].Value
        $ry = [int]$leftMatch.Groups[2].Value
        Assert ([Math]::Abs($rx - 512) -le 3 -and [Math]::Abs($ry - 320) -le 3) ("centre click should map near 512,320 but was $rx,$ry")

        # ---- fit / 1:1 toggle ----
        [UiNative]::Click((Get-Button $main 'View: Fit').Hwnd)
        Wait-Until { ($null -ne (Get-Buttons $main | Where-Object { $_.Text -eq 'View: 1:1' })) } 2000 'view mode 1:1'
        Wait-Until { [UiNative]::Children($main).Count -ge 1 } 1000 'layout'
        # Scrollbars are themed and may be child windows; capture the visual result.
        Start-Sleep -Milliseconds 250
        Capture $app 'ui-03-actual-size.png' | Out-Null
        [UiNative]::Click((Get-Button $main 'View: 1:1').Hwnd)
        Wait-Until { ($null -ne (Get-Buttons $main | Where-Object { $_.Text -eq 'View: Fit' })) } 2000 'view mode fit'
        Start-Sleep -Milliseconds 200

        # ---- full screen, reveal toolbar at top edge, exit ----
        [UiNative]::Click((Get-Button $main 'Full screen (F11)').Hwnd)
        Wait-Until { ($null -ne (Get-Buttons $main | Where-Object { $_.Text -eq 'Exit full screen (F11)' })) } 2500 'full screen button text'
        Start-Sleep -Milliseconds 350
        $exitButtonHidden = Get-Buttons $main | Where-Object { $_.Text -eq 'Exit full screen (F11)' } | Select-Object -First 1
        Assert (-not $exitButtonHidden.Visible) 'toolbar should be hidden in full screen'
        Capture $app 'ui-04-fullscreen.png' | Out-Null
        $view = Get-ViewWindow $main
        $viewSize = [UiNative]::ClientSize($view.Hwnd)
        [UiNative]::Mouse($view.Hwnd, 0x0200, 0, [int]($viewSize[0] / 2), 1)
        Wait-Until {
            $b = Get-Buttons $main | Where-Object { $_.Text -eq 'Exit full screen (F11)' } | Select-Object -First 1
            $null -ne $b -and $b.Visible
        } 2000 'full-screen toolbar revealed'
        Start-Sleep -Milliseconds 120
        Capture $app 'ui-05-fullscreen-bar.png' | Out-Null
        [UiNative]::Click((Get-Button $main 'Exit full screen (F11)').Hwnd)
        Wait-Until { ($null -ne (Get-Buttons $main | Where-Object { $_.Text -eq 'Full screen (F11)' })) } 2500 'windowed mode restored'
        Start-Sleep -Milliseconds 300

        # ---- F11 shortcut toggles full screen both ways ----
        $view = Get-ViewWindow $main
        [UiNative]::Key($view.Hwnd, 0x7A, $true)   # F11 down
        [UiNative]::Key($view.Hwnd, 0x7A, $false)  # F11 up
        Wait-Until { ($null -ne (Get-Buttons $main | Where-Object { $_.Text -eq 'Exit full screen (F11)' })) } 2500 'F11 entered full screen'
        Start-Sleep -Milliseconds 320
        $view = Get-ViewWindow $main
        [UiNative]::Key($view.Hwnd, 0x7A, $true)
        [UiNative]::Key($view.Hwnd, 0x7A, $false)
        Wait-Until { ($null -ne (Get-Buttons $main | Where-Object { $_.Text -eq 'Full screen (F11)' })) } 2500 'F11 exited full screen'
        Start-Sleep -Milliseconds 250

        # ---- disconnect and reconnect using the password box (no dialog) ----
        [UiNative]::Click((Get-Button $main 'Disconnect').Hwnd)
        Wait-Until { (Get-StatusText $main) -eq 'Disconnected' } 3000 'disconnected status'
        Wait-Until { (Get-LogText $mock) -match 'CLIENT disconnected' } 3000 'server saw disconnect'

        $edits = Get-Edits $main
        [UiNative]::SetText($edits[2].Hwnd, 'secret')
        [UiNative]::Click((Get-Button $main 'Connect').Hwnd)
        Wait-Until { (Get-StatusText $main) -match '^Connected to ' } 6000 'reconnected status'
        Start-Sleep -Milliseconds 250
        Assert ($null -eq (Get-TopWindow $app.Id 'GoVNC - VNC password')) 'no password dialog when the password box is filled'
        [UiNative]::Click((Get-Button $main 'Disconnect').Hwnd)
        Wait-Until { (Get-StatusText $main) -eq 'Disconnected' } 3000 'final disconnect'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 2: CLI auto-connect with environment password, error states
# ======================================================================
Test-Case 'CLI auto-connect with GOVNC_PASSWORD and wrong-password overlay' {
    $mock = Start-Mock 5922 'vnc' 'cli-secret'
    $app = Start-App @('127.0.0.1:5922', '--no-password-prompt') @{ GOVNC_PASSWORD = 'cli-secret' }
    try {
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5922' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 6000 'CLI connection'
        Capture $app 'ui-06-cli-connected.png' | Out-Null
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }

    $mock2 = Start-Mock 5923 'vnc' 'right-password'
    $app2 = Start-App @('127.0.0.1:5923', '--password', 'wrong-password', '--no-password-prompt')
    try {
        $main2 = $app2.MainWindowHandle
        Wait-Until { (Get-StatusText $main2) -eq 'Authentication failed' } 5000 'CLI authentication failure overlay'
        Assert ((Get-LogText $mock2) -match 'AUTH failed') 'server should log failed auth'
        Assert ($null -eq (Get-TopWindow $app2.Id 'GoVNC - Authentication failed')) 'no retry dialog with --no-password-prompt'
        Capture $app2 'ui-07-auth-failed.png' | Out-Null
    }
    finally {
        Stop-ProcessSafe $app2
        Stop-ProcessSafe $mock2.Process
    }
}

# ======================================================================
# Test 3: 1:1 mode with a remote desktop larger than the window
# ======================================================================
Test-Case 'Actual-size mode uses scrollbars when the remote desktop is larger' {
    $mock = Start-Mock 5925 'none' '' 1600 900
    $app = Start-App @('127.0.0.1:5925', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5925' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 6000 'large-remote connection'
        $view = Get-ViewWindow $main
        Assert (-not [UiNative]::HasScrollBars($view.Hwnd)) 'fit mode should not show scrollbars'
        [UiNative]::Click((Get-Button $main 'View: Fit').Hwnd)
        Wait-Until { $null -ne (Get-Buttons $main | Where-Object { $_.Text -eq 'View: 1:1' }) } 2000 'large remote 1:1 mode'
        Wait-Until { [UiNative]::HasScrollBars($view.Hwnd) } 2000 'scrollbars in 1:1 mode'
        Start-Sleep -Milliseconds 300
        Capture $app 'ui-09-large-actual-size.png' | Out-Null
        # Scroll to the bottom-right: both scrollbar positions should advance and the view must repaint.
        [UiNative]::VerticalScroll($view.Hwnd, 7) # SB_BOTTOM
        Wait-Until { [UiNative]::VerticalScrollPosition($view.Hwnd) -gt 0 } 2000 'vertical scroll position'
        Start-Sleep -Milliseconds 250
        Capture $app 'ui-10-large-scrolled.png' | Out-Null
        [UiNative]::Click((Get-Button $main 'View: 1:1').Hwnd)
        Wait-Until { -not [UiNative]::HasScrollBars($view.Hwnd) } 2000 'scrollbars removed in fit mode'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 4: bidirectional clipboard sync (server -> local, local -> server, no echo)
# ======================================================================
Test-Case 'Bidirectional clipboard sync with no echo loop' {
    $hadOriginal = $false
    $originalClipboard = $null
    try { $originalClipboard = Get-Clipboard -Raw -ErrorAction Stop; $hadOriginal = $true } catch { }

    $mock = Start-Mock 5926 'none' '' 1024 640 'remote-clipboard-from-server'
    $app = Start-App @('127.0.0.1:5926', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until {
            (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5926' -and
            (Get-LogText $mock) -match 'SERVER full update \(ZRLE \+ Cursor \+ Clipboard\)' -and
            (Get-LogText $mock) -match 'SERVER incremental raw blocks'
        } 6000 'clipboard session connected'

        # Remote -> local: the mock server sends ServerCutText with the first full frame.
        Wait-Until { ((Get-Clipboard -Raw) -replace "`r`n", "`n") -eq 'remote-clipboard-from-server' } 4000 'server clipboard on local clipboard'
        Start-Sleep -Milliseconds 1100   # several 250 ms poll intervals; no echo allowed
        Assert (-not ((Get-LogText $mock) -match 'CLIENT CutText')) 'remote clipboard must not be echoed back to the server'

        # Local -> remote: copying text locally sends ClientCutText with the exact Latin-1 bytes.
        $localText = 'local-clipboard-from-client'
        Set-Clipboard -Value $localText
        $latin1 = [Text.Encoding]::GetEncoding(28591)
        $expectedBase64 = [Convert]::ToBase64String($latin1.GetBytes($localText))
        $expectedPattern = 'CLIENT CutText length=' + $localText.Length + ' base64=' + [regex]::Escape($expectedBase64)
        Wait-Until { (Get-LogText $mock) -match $expectedPattern } 4000 'local clipboard sent to server'
        Start-Sleep -Milliseconds 1100
        $sendCount = ([regex]::Matches((Get-LogText $mock), 'CLIENT CutText')).Count
        Assert ($sendCount -eq 1) ("local clipboard should be sent once, but was sent $sendCount times")

        # A second local copy replaces the baseline and is sent once more.
        Set-Clipboard -Value 'second-local-copy'
        $secondBase64 = [Convert]::ToBase64String($latin1.GetBytes('second-local-copy'))
        $secondPattern = 'CLIENT CutText length=17 base64=' + [regex]::Escape($secondBase64)
        Wait-Until { (Get-LogText $mock) -match $secondPattern } 4000 'second local clipboard sent to server'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
        try {
            if ($hadOriginal -and $null -ne $originalClipboard) { Set-Clipboard -Value $originalClipboard }
            else { Set-Clipboard -Value '' }
        } catch { }
    }
}

# ======================================================================
# Test 5: connection refused shows an error (no silent failure)
# ======================================================================
Test-Case 'Connection refused reports a clear error' {
    $app = Start-App @('127.0.0.1:5999', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -eq 'Connection failed' } 6000 'connection refused overlay'
        Capture $app 'ui-08-connection-refused.png' | Out-Null
    }
    finally {
        Stop-ProcessSafe $app
    }
}

# ======================================================================
# Test 6: VeNCrypt/TLS X509Vnc CLI with pinned fingerprint + ZRLE frames
# ======================================================================
Test-Case 'VeNCrypt/TLS X509Vnc with pinned certificate and ZRLE' {
    $mock = Start-Mock 5927 'vencrypt' 'tls-secret'
    $app = Start-App @('127.0.0.1:5927', '--tls-fingerprint', $testCertSha256, '--password', 'tls-secret', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until {
            (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5927' -and
            (Get-LogText $mock) -match 'TLS established Tls12' -and
            (Get-LogText $mock) -match 'VENCRYPT subtype=261' -and
            (Get-LogText $mock) -match 'AUTH ok' -and
            (Get-LogText $mock) -match 'SERVER full update \(ZRLE \+ Cursor\)' -and
            (Get-LogText $mock) -match 'SERVER incremental raw blocks'
        } 8000 'VeNCrypt X509Vnc connection'
        Assert ((Get-LogText $mock) -match 'CLIENT chose security 19') 'client should pick VeNCrypt'
        Assert ((Get-LogText $mock) -match 'CLIENT SetEncodings 16,5,1,2,0,-223,-239') 'ZRLE should be advertised first'
        # The status bar's right label reports the transport once connected.
        Wait-Until { [bool]([UiNative]::Children($main) | Where-Object { $_.Class -like '*STATIC*' -and $_.Text -match 'TLS' }) } 3000 'TLS indicator in status bar'
        Start-Sleep -Milliseconds 300
        Capture $app 'ui-11-vencrypt.png' | Out-Null
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 7: interactive untrusted-certificate prompt + X509Plain credentials
#         prompt + wrong-password retry + trust cache
# ======================================================================
Test-Case 'Untrusted TLS certificate prompt, X509Plain credentials prompt and retry' {
    $mock = Start-Mock 5928 'vencrypt-plain' 'plain-secret' 1024 640 '' 'alice'
    $app = Start-App @('127.0.0.1:5928', '--username', 'alice')
    try {
        $main = $app.MainWindowHandle

        # 1. Untrusted self-signed certificate: the trust dialog must be shown before credentials.
        $certDialog = Wait-Dialog $app.Id 'GoVNC - Untrusted TLS certificate'
        $trustButton = Get-Button $certDialog.Hwnd 'Trust and Connect'
        Assert ($null -ne (Get-Button $certDialog.Hwnd 'Cancel')) 'certificate dialog should have a Cancel button'
        [UiNative]::Click($trustButton.Hwnd)

        # 2. Credentials dialog (username prefilled from --username). Enter a wrong password first.
        $credDialog = Wait-Dialog $app.Id 'GoVNC - VeNCrypt credentials'
        $credEdits = @(Get-Edits $credDialog.Hwnd | Sort-Object Y)
        Assert ($credEdits.Count -ge 2) 'credentials dialog should have username and password fields'
        [UiNative]::SetText($credEdits[0].Hwnd, 'alice')
        [UiNative]::SetText($credEdits[1].Hwnd, 'wrong-password')
        [UiNative]::Click((Get-Button $credDialog.Hwnd 'OK').Hwnd)

        # 3. Authentication failed -> credentials dialog again. The certificate prompt must NOT
        #    reappear (trusted for this GoVNC session) and the username should still be prefilled.
        Wait-Until { (Get-LogText $mock) -match 'PLAIN AUTH failed' } 5000 'server rejecting wrong Plain credentials'
        $retryDialog = Wait-Dialog $app.Id 'GoVNC - Authentication failed'
        Assert ($null -eq (Get-TopWindow $app.Id 'GoVNC - Untrusted TLS certificate')) 'trusted certificate should not prompt again'
        $retryEdits = @(Get-Edits $retryDialog.Hwnd | Sort-Object Y)
        [UiNative]::SetText($retryEdits[0].Hwnd, 'alice')
        [UiNative]::SetText($retryEdits[1].Hwnd, 'plain-secret')
        [UiNative]::Click((Get-Button $retryDialog.Hwnd 'OK').Hwnd)

        Wait-Until {
            (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5928' -and
            (Get-LogText $mock) -match 'PLAIN AUTH ok user=alice' -and
            (Get-LogText $mock) -match 'VENCRYPT subtype=262' -and
            (Get-LogText $mock) -match 'SERVER incremental raw blocks'
        } 8000 'VeNCrypt X509Plain connection after retry'
        Assert ((Get-LogText $mock) -match 'PLAIN AUTH failed') 'the wrong-password attempt should be in the server log'
        Assert ($null -eq (Get-TopWindow $app.Id 'GoVNC - Untrusted TLS certificate')) 'no certificate prompt after successful connection'
        Start-Sleep -Milliseconds 300
        Capture $app 'ui-12-vencrypt-plain.png' | Out-Null
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 8: VeNCrypt offer without usable subtypes falls back to classic VNC auth
# ======================================================================
Test-Case 'Unsupported VeNCrypt subtypes fall back to classic VNC authentication' {
    $mock = Start-Mock 5929 'vencrypt' 'fallback-secret' 1024 640 '' 'alice' '258,259'
    $app = Start-App @('127.0.0.1:5929', '--password', 'fallback-secret', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until {
            (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5929' -and
            (Get-LogText $mock) -match 'AUTH ok' -and
            (Get-LogText $mock) -match 'SERVER incremental raw blocks'
        } 9000 'classic fallback connection'
        $logText = Get-LogText $mock
        Assert ($logText -match 'CLIENT chose security 19') 'first attempt should select VeNCrypt'
        Assert ($logText -match 'CLIENT chose security 2') 'fallback attempt should select classic VNC authentication'
        Assert (-not ($logText -match 'TLS established')) 'fallback must not claim TLS'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 9: auto-reconnect after an unexpected server-side drop
# ======================================================================
Test-Case 'Auto-reconnect after unexpected drop' {
    $mock = Start-Mock 5933 'none' '' 1024 640 '' '' '' 1200
    $app = Start-App @('127.0.0.1:5933', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until {
            (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5933' -and
            (Get-LogText $mock) -match 'SERVER incremental raw blocks'
        } 8000 'initial connection before forced drop'
        Wait-Until { (Get-LogText $mock) -match 'SERVER dropping connection for reconnect test' } 6000 'mock server dropping the connection'
        Wait-Until { (Get-StatusText $main) -match '^Reconnecting' } 3500 'reconnecting status'
        Assert ($null -ne (@(Get-Buttons $main | Where-Object { $_.Text -eq 'Cancel' }) | Select-Object -First 1)) 'Disconnect button should become Cancel while reconnecting'
        Assert ((Get-WindowTitle $main) -match 'reconnecting to 127\.0\.0\.1:5933') 'title should show reconnect target'
        Wait-Until {
            (Get-ConnectionCount $mock) -ge 2 -and
            (Get-StatusText $main) -match '^Connected to 127\.0\.0\.1:5933'
        } 9000 'automatic reconnect'
        Wait-Until { ([regex]::Matches((Get-LogText $mock), 'SERVER full update \(ZRLE \+ Cursor\)')).Count -ge 2 } 6000 'fresh full frame after reconnect'
        Wait-Until { (Get-StatusText $main) -match '^Connected' } 3000 'connected status after reconnect'
        Start-Sleep -Milliseconds 300
        Capture $app 'ui-15-reconnected.png' | Out-Null
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 10: Cancel during reconnect wait stops retrying
# ======================================================================
Test-Case 'Cancel during reconnect wait stops retrying' {
    $mock = Start-Mock 5934 'none' '' 1024 640 '' '' '' 700
    $app = Start-App @('127.0.0.1:5934', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -match '^Connected' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 8000 'connected before drop'
        Wait-Until { (Get-LogText $mock) -match 'SERVER dropping connection for reconnect test' } 5000 'forced drop'
        Wait-Until { (Get-StatusText $main) -match '^Reconnecting' } 3500 'reconnecting status'
        [UiNative]::Click((Get-Button $main 'Cancel').Hwnd)
        Wait-Until { (Get-StatusText $main) -eq 'Disconnected' } 3000 'disconnected after cancel'
        Start-Sleep -Milliseconds 1900   # longer than the first 1 s backoff
        Assert ((Get-ConnectionCount $mock) -eq 1) 'no reconnect attempt should run after Cancel'
        Assert ($null -ne (Get-Button $main 'Disconnect')) 'button label should return to Disconnect'
        Assert ((Get-WindowTitle $main) -eq 'GoVNC') 'window title should return to idle state'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 11: --no-reconnect disables automatic reconnect
# ======================================================================
Test-Case '--no-reconnect leaves the session down after a drop' {
    $mock = Start-Mock 5935 'none' '' 1024 640 '' '' '' 700
    $app = Start-App @('127.0.0.1:5935', '--no-password-prompt', '--no-reconnect')
    try {
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -match '^Connected' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 8000 'connected before drop'
        Wait-Until { (Get-LogText $mock) -match 'SERVER dropping connection for reconnect test' } 5000 'forced drop'
        Wait-Until { (Get-StatusText $main) -eq 'Connection failed' } 4000 'terminal failure status'
        Start-Sleep -Milliseconds 1600
        Assert ((Get-ConnectionCount $mock) -eq 1) 'no reconnect attempt should run with --no-reconnect'
        Assert ((Get-WindowTitle $main) -eq 'GoVNC') 'title should be idle after terminal failure'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 12: View-only mode via Tools menu blocks input and shows indicators
# ======================================================================
Test-Case 'View-only mode via Tools menu blocks and restores input' {
    $mock = Start-Mock 5936 'none' ''
    $app = Start-App @('127.0.0.1:5936', '--no-password-prompt')
    try {
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -match '^Connected' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 8000 'connected session'
        Assert (-not ((Get-WindowTitle $main) -match '\[View only\]')) 'view-only should be off initially'

        # Tools item 5 while connected: Save screenshot, Send clipboard now, [sep], Send local, Receive remote, [sep], View only
        Invoke-ToolsItem $app.Id $main 5
        Wait-Until {
            (Get-WindowTitle $main) -match '\[View only\]' -and
            (Get-InfoText $main) -match '^VIEW ONLY'
        } 3000 'view-only indicators'
        Capture $app 'ui-18-view-only.png' | Out-Null

        $view = Get-ViewWindow $main
        $size = [UiNative]::ClientSize($view.Hwnd)
        $cx = [int]($size[0] / 2); $cy = [int]($size[1] / 2)
        $marker = (Get-LogText $mock).Length
        [UiNative]::Key($view.Hwnd, 0x41, $true)   # A
        [UiNative]::Key($view.Hwnd, 0x41, $false)
        [UiNative]::Mouse($view.Hwnd, 0x0200, 0, $cx, $cy)
        [UiNative]::Mouse($view.Hwnd, 0x0201, 1, $cx, $cy)
        [UiNative]::Mouse($view.Hwnd, 0x0202, 0, $cx, $cy)
        Start-Sleep -Milliseconds 700
        $logText = Get-LogText $mock
        $newLog = if ($logText.Length -gt $marker) { $logText.Substring($marker) } else { '' }
        Assert (-not ($newLog -match 'KEY ')) 'keyboard events must not reach the server in view-only mode'
        Assert (-not ($newLog -match 'POINTER mask=1 ')) 'mouse button events must not reach the server in view-only mode'

        # Toggle View only off again; input must work immediately.
        Invoke-ToolsItem $app.Id $main 5
        Wait-Until { -not ((Get-WindowTitle $main) -match '\[View only\]') -and -not ((Get-InfoText $main) -match '^VIEW ONLY') } 3000 'view-only indicators cleared'
        $marker = (Get-LogText $mock).Length
        [UiNative]::Key($view.Hwnd, 0x42, $true)   # B
        [UiNative]::Key($view.Hwnd, 0x42, $false)
        Wait-Until {
            $text = Get-LogText $mock
            $text.Length -gt $marker -and ($text.Substring($marker) -match 'KEY down=1 keysym=0x000000(62|42)')
        } 3000 'input restored after view-only off'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
    }
}

# ======================================================================
# Test 13: Clipboard CLI modes (send only / off)
# ======================================================================
Test-Case 'Clipboard CLI modes: send-only ignores remote, off ignores both' {
    $hadOriginal = $false
    $originalClipboard = $null
    try { $originalClipboard = Get-Clipboard -Raw -ErrorAction Stop; $hadOriginal = $true } catch { }
    try {
        $latin1 = [Text.Encoding]::GetEncoding(28591)

        # --clipboard send: remote ServerCutText must NOT replace the local clipboard; local copies still go out.
        Set-Clipboard -Value 'send-only-baseline'
        $mock = Start-Mock 5937 'none' '' 1024 640 'remote-must-not-arrive'
        $app = Start-App @('127.0.0.1:5937', '--no-password-prompt', '--clipboard', 'send')
        try {
            $main = $app.MainWindowHandle
            Wait-Until { (Get-StatusText $main) -match '^Connected' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 8000 'send-only connected'
            Start-Sleep -Milliseconds 800
            Assert (((Get-Clipboard -Raw) -replace "`r`n", "`n") -eq 'send-only-baseline') 'receive=off must ignore ServerCutText'
            Set-Clipboard -Value 'send-only-local'
            $b64 = [Convert]::ToBase64String($latin1.GetBytes('send-only-local'))
            Wait-Until { (Get-LogText $mock) -match ('CLIENT CutText length=15 base64=' + [regex]::Escape($b64)) } 4000 'send-only local clipboard reached server'
        }
        finally {
            Stop-ProcessSafe $app
            Stop-ProcessSafe $mock.Process
        }

        # --clipboard off: neither direction is synchronized.
        Set-Clipboard -Value 'off-baseline'
        $mock2 = Start-Mock 5938 'none' '' 1024 640 'remote-off-ignored'
        $app2 = Start-App @('127.0.0.1:5938', '--no-password-prompt', '--clipboard', 'off')
        try {
            $main2 = $app2.MainWindowHandle
            Wait-Until { (Get-StatusText $main2) -match '^Connected' -and (Get-LogText $mock2) -match 'SERVER incremental raw blocks' } 8000 'clipboard-off connected'
            Set-Clipboard -Value 'off-local-change'
            Start-Sleep -Milliseconds 1100
            Assert (((Get-Clipboard -Raw) -replace "`r`n", "`n") -eq 'off-local-change') 'clipboard=off must not apply remote text'
            Assert (-not ((Get-LogText $mock2) -match 'CLIENT CutText')) 'clipboard=off must not send local text'
        }
        finally {
            Stop-ProcessSafe $app2
            Stop-ProcessSafe $mock2.Process
        }
    }
    finally {
        try {
            if ($hadOriginal -and $null -ne $originalClipboard) { Set-Clipboard -Value $originalClipboard }
            else { Set-Clipboard -Value '' }
        } catch { }
    }
}

# ======================================================================
# Test 14: Tools clipboard controls (send off, Send clipboard now, re-enable)
# ======================================================================
Test-Case 'Tools clipboard controls: send off, Send clipboard now, re-enable' {
    $hadOriginal = $false
    $originalClipboard = $null
    try { $originalClipboard = Get-Clipboard -Raw -ErrorAction Stop; $hadOriginal = $true } catch { }
    $latin1 = [Text.Encoding]::GetEncoding(28591)
    $mock = Start-Mock 5939 'none' ''
    $app = $null
    try {
        Set-Clipboard -Value 'tools-baseline'
        $app = Start-App @('127.0.0.1:5939', '--no-password-prompt')
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -match '^Connected' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 8000 'connected for clipboard tools'
        Start-Sleep -Milliseconds 500

        # Disable Send local clipboard (connected menu item 3).
        Invoke-ToolsItem $app.Id $main 3
        $marker = (Get-LogText $mock).Length
        Set-Clipboard -Value 'tools-send-off'
        Start-Sleep -Milliseconds 1000
        $logText = Get-LogText $mock
        $newLog = if ($logText.Length -gt $marker) { $logText.Substring($marker) } else { '' }
        Assert (-not ($newLog -match 'CLIENT CutText')) 'Send local clipboard off must suppress automatic sends'

        # Send clipboard now (item 2) must send explicitly even while automatic send is off.
        Invoke-ToolsItem $app.Id $main 2
        $b64 = [Convert]::ToBase64String($latin1.GetBytes('tools-send-off'))
        Wait-Until {
            $text = Get-LogText $mock
            $text.Length -gt $marker -and ($text.Substring($marker) -match ('CLIENT CutText length=14 base64=' + [regex]::Escape($b64)))
        } 4000 'Send clipboard now delivered explicit clipboard'

        # Re-enable Send local clipboard (item 3): current clipboard becomes baseline, so no immediate resend.
        $countBefore = ([regex]::Matches((Get-LogText $mock), 'CLIENT CutText')).Count
        Invoke-ToolsItem $app.Id $main 3
        Start-Sleep -Milliseconds 900
        $countAfterEnable = ([regex]::Matches((Get-LogText $mock), 'CLIENT CutText')).Count
        Assert ($countAfterEnable -eq $countBefore) 're-enabling Send local clipboard must not resend the baseline'

        Set-Clipboard -Value 'tools-after-reenable'
        $b64b = [Convert]::ToBase64String($latin1.GetBytes('tools-after-reenable'))
        Wait-Until { (Get-LogText $mock) -match ('CLIENT CutText length=20 base64=' + [regex]::Escape($b64b)) } 4000 'automatic send works after re-enable'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
        try {
            if ($hadOriginal -and $null -ne $originalClipboard) { Set-Clipboard -Value $originalClipboard }
            else { Set-Clipboard -Value '' }
        } catch { }
    }
}

# ======================================================================
# Test 15: telemetry, dynamic title, screenshot, About dialog
# ======================================================================
Test-Case 'Telemetry, dynamic title, native PNG screenshot and About dialog' {
    $shotDir = Join-Path $artifacts 'screenshots-test'
    Remove-Item $shotDir -Recurse -Force -ErrorAction SilentlyContinue
    New-Item -ItemType Directory -Force $shotDir | Out-Null
    $mock = Start-Mock 5945 'none' ''
    $app = $null
    try {
        $app = Start-App @('127.0.0.1:5945', '--no-password-prompt') @{ GOVNC_SCREENSHOT_DIR = $shotDir }
        $main = $app.MainWindowHandle
        Wait-Until { (Get-StatusText $main) -match '^Connected' -and (Get-LogText $mock) -match 'SERVER incremental raw blocks' } 8000 'connected for telemetry'
        Wait-Until {
            $info = Get-InfoText $main
            $info -match '[1-9]\d* fps' -and $info -match '[1-9]\d* KB/s'
        } 6000 'telemetry fps and rate in info label'
        Assert ((Get-InfoText $main) -match '1024 . 640') 'info label should include remote dimensions'
        Wait-Until {
            $title = Get-WindowTitle $main
            $title -match '127\.0\.0\.1:5945' -and $title -match '1024' -and $title -match '640'
        } 3000 'dynamic title with host and resolution'
        Capture $app 'ui-16-telemetry.png' | Out-Null

        # Save screenshot (item 1 while connected).
        Invoke-ToolsItem $app.Id $main 1
        Wait-Until { @(Get-ChildItem $shotDir -Filter 'GoVNC_*.png').Count -ge 1 } 4000 'screenshot PNG created'
        $shot = @(Get-ChildItem $shotDir -Filter 'GoVNC_*.png' | Sort-Object LastWriteTime -Descending)[0]
        Assert ($shot.Name -match '^GoVNC_127\.0\.0\.1_5945_\d{8}_\d{6}_\d{3}\.png$') ("unexpected screenshot filename: " + $shot.Name)
        Add-Type -AssemblyName System.Drawing
        $image = [System.Drawing.Image]::FromFile($shot.FullName)
        try {
            Assert ($image.Width -eq 1024 -and $image.Height -eq 640) ("screenshot should be native 1024x640, got " + $image.Width + "x" + $image.Height)
        }
        finally { $image.Dispose() }

        # About GoVNC is the last enabled item: one Up from no selection reaches it.
        # The menu stays open while the modal dialog is shown.
        Invoke-ToolsItem $app.Id $main -1 -NoCloseWait
        $about = Wait-Dialog $app.Id 'About GoVNC'
        $aboutText = (Get-Controls $about.Hwnd | Where-Object { $_.Class -like '*STATIC*' } | ForEach-Object { $_.Text }) -join ' '
        Assert ($aboutText -match 'Version 1\.1\.0\.0') ("About dialog should show version, got: " + $aboutText)
        Assert ($aboutText -match 'Portable, no-install VNC viewer') 'About dialog should show the tagline'
        & powershell -NoProfile -ExecutionPolicy Bypass -File $captureScript -ProcessName GoVNC -ProcessId $app.Id -Hwnd $about.Hwnd.ToInt64() -OutPath (Join-Path $artifacts 'ui-17-about.png') | Out-Null
        [UiNative]::Click((Get-Button $about.Hwnd 'OK').Hwnd)
        Wait-Until { $null -eq (Get-TopWindow $app.Id 'About GoVNC') } 3000 'About dialog closed'
    }
    finally {
        Stop-ProcessSafe $app
        Stop-ProcessSafe $mock.Process
        Remove-Item $shotDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

# ======================================================================
# Test 16: --version and --help to a redirected stdout
# ======================================================================
Test-Case '--version and --help report on redirected stdout' {
    $versionOut = Join-Path $artifacts 'version-out.txt'
    $helpOut = Join-Path $artifacts 'help-out.txt'
    Remove-Item $versionOut, $helpOut -ErrorAction SilentlyContinue
    try {
        $p = Start-Process -FilePath $Exe -ArgumentList '--version' -PassThru -Wait -WindowStyle Hidden -RedirectStandardOutput $versionOut
        Assert ($p.ExitCode -eq 0) '--version should exit 0'
        $versionText = [string](Get-Content $versionOut -Raw -ErrorAction SilentlyContinue)
        Assert ($versionText -match 'GoVNC 1\.1\.0\.0') ("--version output was: " + $versionText.Trim())

        $p2 = Start-Process -FilePath $Exe -ArgumentList '--help' -PassThru -Wait -WindowStyle Hidden -RedirectStandardOutput $helpOut
        Assert ($p2.ExitCode -eq 0) '--help should exit 0'
        $helpText = [string](Get-Content $helpOut -Raw -ErrorAction SilentlyContinue)
        Assert ($helpText -match '--view-only' -and $helpText -match '--clipboard' -and $helpText -match '--no-reconnect' -and $helpText -match '--version') '--help should document the new flags'
    }
    finally {
        Remove-Item $versionOut, $helpOut -ErrorAction SilentlyContinue
    }
}

# ======================================================================
# Cleanup and summary
# ======================================================================
foreach ($p in $script:procs) { Stop-ProcessSafe $p }
Write-Output ""
Write-Output ("UI smoke tests: {0} passed, {1} failed." -f $script:passed, $script:failed)
if ($script:failed -ne 0) { exit 1 }
exit 0
