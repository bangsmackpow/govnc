param(
  [Parameter(Mandatory = $true)]
  [string[]]$Paths,
  [string]$TimestampUrl = "http://timestamp.digicert.com"
)

$ErrorActionPreference = "Stop"

$certificateBase64 = $env:WINDOWS_CERTIFICATE_BASE64
if ([string]::IsNullOrWhiteSpace($certificateBase64)) {
  Write-Host "WINDOWS_CERTIFICATE_BASE64 is not configured; skipping Authenticode signing."
  exit 0
}
if ([string]::IsNullOrWhiteSpace($env:RUNNER_TEMP)) {
  throw "RUNNER_TEMP must be set to store the temporary code-signing certificate."
}

$signtool = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin" -Recurse -Filter signtool.exe -ErrorAction SilentlyContinue |
  Where-Object { $_.FullName -match '\\x64\\signtool\.exe$' } |
  Sort-Object FullName -Descending |
  Select-Object -First 1 -ExpandProperty FullName
if ([string]::IsNullOrWhiteSpace($signtool)) {
  throw "Could not locate the x64 signtool.exe in the Windows SDK."
}

$pfxPath = Join-Path $env:RUNNER_TEMP ("openrmm-sign-" + [guid]::NewGuid().ToString("N") + ".pfx")
try {
  [IO.File]::WriteAllBytes($pfxPath, [Convert]::FromBase64String($certificateBase64))
  foreach ($target in $Paths) {
    if (-not (Test-Path -LiteralPath $target -PathType Leaf)) {
      throw "Signing target not found: $target"
    }
    $signArgs = @("sign", "/fd", "SHA256", "/tr", $TimestampUrl, "/td", "SHA256", "/f", $pfxPath)
    if (-not [string]::IsNullOrEmpty($env:WINDOWS_CERTIFICATE_PASSWORD)) {
      $signArgs += @("/p", $env:WINDOWS_CERTIFICATE_PASSWORD)
    }
    $signArgs += $target
    & $signtool @signArgs
    if ($LASTEXITCODE -ne 0) {
      throw "signtool sign failed for $target (exit $LASTEXITCODE)."
    }
    & $signtool verify /pa /all $target
    if ($LASTEXITCODE -ne 0) {
      throw "signtool verify failed for $target (exit $LASTEXITCODE)."
    }
    Write-Host "Signed and verified $target"
  }
}
finally {
  Remove-Item -LiteralPath $pfxPath -Force -ErrorAction SilentlyContinue
}
