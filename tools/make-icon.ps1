# Generates assets\govnc.ico (multi-size, PNG-compressed entries).
# Run from the govnc folder:  powershell -ExecutionPolicy Bypass -File tools\make-icon.ps1
Add-Type -AssemblyName System.Drawing

function New-RoundedRectPath {
    param([float]$X, [float]$Y, [float]$W, [float]$H, [float]$R)
    $path = New-Object System.Drawing.Drawing2D.GraphicsPath
    $d = $R * 2
    $path.AddArc($X, $Y, $d, $d, 180, 90)
    $path.AddArc($X + $W - $d, $Y, $d, $d, 270, 90)
    $path.AddArc($X + $W - $d, $Y + $H - $d, $d, $d, 0, 90)
    $path.AddArc($X, $Y + $H - $d, $d, $d, 90, 90)
    $path.CloseFigure()
    return $path
}

function New-IconBitmap {
    param([int]$Size)
    $bmp = New-Object System.Drawing.Bitmap($Size, $Size, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
    $g.CompositingQuality = [System.Drawing.Drawing2D.CompositingQuality]::HighQuality
    $g.Clear([System.Drawing.Color]::Transparent)

    $s = [float]$Size

    # Rounded square with blue gradient.
    $bgPath = New-RoundedRectPath ($s * 0.04) ($s * 0.04) ($s * 0.92) ($s * 0.92) ($s * 0.20)
    $bgBrush = New-Object System.Drawing.Drawing2D.LinearGradientBrush(
        (New-Object System.Drawing.PointF(0, 0)),
        (New-Object System.Drawing.PointF($s, $s)),
        [System.Drawing.Color]::FromArgb(255, 22, 128, 196),
        [System.Drawing.Color]::FromArgb(255, 8, 62, 104))
    $g.FillPath($bgBrush, $bgPath)

    # Monitor body.
    $bodyPath = New-RoundedRectPath ($s * 0.16) ($s * 0.19) ($s * 0.68) ($s * 0.50) ($s * 0.07)
    $white = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(255, 245, 250, 255))
    $g.FillPath($white, $bodyPath)

    # Screen.
    $screenPath = New-RoundedRectPath ($s * 0.205) ($s * 0.235) ($s * 0.59) ($s * 0.41) ($s * 0.035)
    $screenBrush = New-Object System.Drawing.Drawing2D.LinearGradientBrush(
        (New-Object System.Drawing.PointF(0, $s * 0.235)),
        (New-Object System.Drawing.PointF(0, $s * 0.645)),
        [System.Drawing.Color]::FromArgb(255, 16, 52, 84),
        [System.Drawing.Color]::FromArgb(255, 7, 28, 48))
    $g.FillPath($screenBrush, $screenPath)

    # Play / connect triangle on the screen.
    $triangle = @(
        (New-Object System.Drawing.PointF(($s * 0.43), ($s * 0.33))),
        (New-Object System.Drawing.PointF(($s * 0.43), ($s * 0.54))),
        (New-Object System.Drawing.PointF(($s * 0.63), ($s * 0.435)))
    )
    $g.FillPolygon($white, $triangle)

    # Stand and base.
    $g.FillRectangle($white, $s * 0.445, $s * 0.665, $s * 0.11, $s * 0.10)
    $basePath = New-RoundedRectPath ($s * 0.31) ($s * 0.75) ($s * 0.38) ($s * 0.065) ($s * 0.032)
    $g.FillPath($white, $basePath)

    $g.Dispose()
    return $bmp
}

$sizes = @(16, 24, 32, 48, 64, 128, 256)
$images = @()
foreach ($sz in $sizes) {
    $bmp = New-IconBitmap $sz
    $ms = New-Object System.IO.MemoryStream
    $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
    $images += ,@($sz, $ms.ToArray())
    $bmp.Dispose()
    $ms.Dispose()
}

$outPath = Join-Path $PSScriptRoot '..\assets\govnc.ico'
$outPath = [System.IO.Path]::GetFullPath($outPath)
$fs = [System.IO.File]::Create($outPath)
$bw = New-Object System.IO.BinaryWriter($fs)
$bw.Write([uint16]0)
$bw.Write([uint16]1)
$bw.Write([uint16]$images.Count)

$offset = 6 + 16 * $images.Count
foreach ($entry in $images) {
    $sz = [int]$entry[0]
    $data = [byte[]]$entry[1]
    $bw.Write([byte]($(if ($sz -ge 256) { 0 } else { $sz })))
    $bw.Write([byte]($(if ($sz -ge 256) { 0 } else { $sz })))
    $bw.Write([byte]0)
    $bw.Write([byte]0)
    $bw.Write([uint16]1)
    $bw.Write([uint16]32)
    $bw.Write([uint32]$data.Length)
    $bw.Write([uint32]$offset)
    $offset += $data.Length
}
foreach ($entry in $images) {
    $bw.Write([byte[]]$entry[1])
}
$bw.Flush()
$bw.Close()
$fs.Close()
Write-Output "Wrote $outPath ($((Get-Item $outPath).Length) bytes)"
