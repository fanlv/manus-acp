param([switch]$Uninstall, [string]$Version)
$ErrorActionPreference = 'Stop'
$base = 'https://github.com/fanlv/manus-acp/releases'
$bin = Join-Path $HOME '.local\bin'
$target = Join-Path $bin 'manus-acp.exe'
if (Test-Path -LiteralPath $target) {
    $existing = Get-Item -LiteralPath $target -Force
    if ($existing.PSIsContainer -or ($existing.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "Refusing to modify a directory or link at $target"
    }
    if ($Uninstall) { Remove-Item -LiteralPath $target -Force }
}
if ($Uninstall) { Write-Output "Removed $target. Session data and credentials were kept."; return }

if (!$Version) {
    $request = [Net.WebRequest]::Create("$base/latest")
    $request.Method = 'HEAD'
    $request.AllowAutoRedirect = $false
    $request.Timeout = 15000
    $response = $request.GetResponse()
    try {
        $location = $response.Headers['Location']
        $prefix = "$base/tag/"
        if (!$location -or !$location.StartsWith($prefix + 'v')) { throw 'Invalid latest release redirect' }
        $Version = $location.Substring($prefix.Length)
    } finally {
        $response.Close()
    }
}
$Version = $Version -replace '^v', ''
if ($Version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+$') { throw 'Invalid release version' }
$cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
switch ($cpu) {
    'AMD64' { $arch = 'amd64' }
    'ARM64' { $arch = 'arm64' }
    default { throw "Unsupported architecture $cpu" }
}
$asset = "manus-acp-windows-$arch.exe"
$release = "$base/download/v$Version"
[IO.Directory]::CreateDirectory($bin) | Out-Null
$tmp = Join-Path $bin ("manus-acp-" + [guid]::NewGuid().ToString() + ".exe")
try {
    $sums = (Invoke-RestMethod "$release/sha256sums.txt").ToString()
    $match = [regex]::Match($sums, '(?m)^([0-9a-f]{64})\s+' + [regex]::Escape($asset) + '\r?$')
    if (!$match.Success) { throw "No checksum for $asset" }
    Invoke-WebRequest -UseBasicParsing -Uri "$release/$asset" -OutFile $tmp
    if ((Get-FileHash -LiteralPath $tmp -Algorithm SHA256).Hash -ne $match.Groups[1].Value) { throw "SHA-256 mismatch for $asset" }
    if ((& $tmp --version) -ne "manus-acp $Version") { throw 'Binary version mismatch' }
    if ([IO.File]::Exists($target)) { [IO.File]::Replace($tmp, $target, $null) }
    else { [IO.File]::Move($tmp, $target) }
    Write-Output "Installed manus-acp $Version at $target"
} finally {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Force }
}
