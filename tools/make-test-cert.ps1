# Generates tests\TestCert.cs: a throwaway self-signed localhost certificate for
# the mock TLS server used by the test suite. The generated file is git-ignored;
# it is not a secret and must never be committed.
#
# Run with Windows PowerShell 5.1 (build.ps1 does this automatically when needed):
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\make-test-cert.ps1
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\make-test-cert.ps1 -Force
param(
    [switch]$Force
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$outPath = Join-Path $root 'tests\TestCert.cs'

if ((Test-Path $outPath) -and -not $Force) {
    Write-Output "Test certificate already exists: $outPath"
    exit 0
}

if (-not (Get-Command New-SelfSignedCertificate -ErrorAction SilentlyContinue)) {
    throw 'New-SelfSignedCertificate is not available. Run this script with Windows PowerShell 5.1 (powershell.exe), which includes the PKI module.'
}

$passwordText = 'govnc-test'
$securePassword = ConvertTo-SecureString -String $passwordText -Force -AsPlainText

# Create the certificate in the per-user store (no admin rights required), export it
# as a PFX, then remove it from the store so nothing is left behind on the machine.
$cert = New-SelfSignedCertificate `
    -Type Custom `
    -Subject 'CN=GoVNC Test Server' `
    -DnsName 'localhost', '127.0.0.1' `
    -CertStoreLocation 'Cert:\CurrentUser\My' `
    -KeyAlgorithm RSA `
    -KeyLength 2048 `
    -HashAlgorithm SHA256 `
    -KeyExportPolicy Exportable `
    -NotAfter (Get-Date).AddYears(5) `
    -FriendlyName 'GoVNC Test Server'

try {
    $pfx = $cert.Export([System.Security.Cryptography.X509Certificates.X509ContentType]::Pfx, $securePassword)
    if ($null -eq $pfx -or $pfx.Length -eq 0) { throw 'Certificate export returned no data.' }

    $sha256 = [System.Security.Cryptography.SHA256]::Create()
    try {
        $rawHash = $sha256.ComputeHash($cert.RawData)
    }
    finally {
        $sha256.Dispose()
    }
    $hashHex = ($rawHash | ForEach-Object { $_.ToString('X2') }) -join ''
    $base64 = [Convert]::ToBase64String($pfx)

    $lines = New-Object System.Collections.Generic.List[string]
    $lines.Add('using System;')
    $lines.Add('using System.Security.Cryptography.X509Certificates;')
    $lines.Add('')
    $lines.Add('namespace GoVnc.Tests')
    $lines.Add('{')
    $lines.Add('    // AUTO-GENERATED, GIT-IGNORED test-only certificate for the local TLS mock server.')
    $lines.Add('    // Created by tools\make-test-cert.ps1. It is not a secret and must never be committed.')
    $lines.Add('    internal static class TestCert')
    $lines.Add('    {')
    $lines.Add('        public const string Password = "' + $passwordText + '";')
    $lines.Add('        public const string Sha256 = "' + $hashHex + '";')
    $lines.Add('        public const string PfxBase64 =')
    for ($offset = 0; $offset -lt $base64.Length; $offset += 100) {
        $length = [Math]::Min(100, $base64.Length - $offset)
        $chunk = $base64.Substring($offset, $length)
        $terminator = if ($offset + $length -lt $base64.Length) { ' +' } else { ';' }
        $lines.Add('            "' + $chunk + '"' + $terminator)
    }
    $lines.Add('')
    $lines.Add('        public static X509Certificate2 Load()')
    $lines.Add('        {')
    $lines.Add('            return new X509Certificate2(Convert.FromBase64String(PfxBase64), Password, X509KeyStorageFlags.Exportable);')
    $lines.Add('        }')
    $lines.Add('    }')
    $lines.Add('}')

    New-Item -ItemType Directory -Force (Split-Path $outPath) | Out-Null
    Set-Content -Path $outPath -Value $lines -Encoding UTF8
    Write-Output "Generated $outPath (SHA-256 $hashHex)"
}
finally {
    Remove-Item ('Cert:\CurrentUser\My\' + $cert.Thumbprint) -Force -ErrorAction SilentlyContinue
}
