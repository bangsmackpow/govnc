# Builds GoVNC and its test helpers, then runs every test suite.
#
# Usage:
#   powershell -NoProfile -ExecutionPolicy Bypass -File test.ps1
#   powershell -NoProfile -ExecutionPolicy Bypass -File test.ps1 -NoUi
param(
    [switch]$NoUi,
    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

if (-not $SkipBuild) {
    & (Join-Path $root 'build.ps1') -Tests
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

$failed = 0

Write-Output ''
Write-Output '=== Protocol tests ==='
& (Join-Path $root 'tests\bin\ProtocolTests.exe')
if ($LASTEXITCODE -ne 0) { $failed++ }

Write-Output ''
Write-Output '=== Cursor builder tests ==='
& (Join-Path $root 'tests\bin\CursorBuilderTests.exe')
if ($LASTEXITCODE -ne 0) { $failed++ }

if (-not $NoUi) {
    Write-Output ''
    Write-Output '=== UI smoke tests ==='
    & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'tests\ui-smoke.ps1')
    if ($LASTEXITCODE -ne 0) { $failed++ }
}

Write-Output ''
if ($failed -ne 0) {
    Write-Output "TEST RUN FAILED ($failed suite(s) failed)."
    exit 1
}
Write-Output 'ALL TEST SUITES PASSED.'
exit 0
