param(
    [string]$Archive = (Join-Path $PSScriptRoot 'dist\update-probes'),
    [string]$Go
)
$ErrorActionPreference = 'Stop'
if (!$Go) {
    $command = Get-Command go -ErrorAction SilentlyContinue
    if ($command) { $Go = $command.Source } else { $Go = Join-Path $PSScriptRoot '..\.build-tools\go\bin\go.exe' }
}
$version = [regex]::Match((Get-Content (Join-Path $PSScriptRoot 'update.go') -Raw), '(?m)^const appVersion = "(2\.\d+\.\d+)"').Groups[1].Value
if (!$version) { throw 'Missing or unsupported update version.' }
$pin = Join-Path $PSScriptRoot 'update_data\auralux.p256'
if ((Get-FileHash -LiteralPath $pin -Algorithm SHA256).Hash -ne '0484EB3F3BA8081417913DE9384487F1B944891AD6839192E5A371278BBB57B4') { throw 'Review changed Auralux update pin before building.' }
$root = [IO.Directory]::CreateDirectory($Archive).FullName
$stage = Join-Path $root ([guid]::NewGuid().ToString() + '.exe')
Push-Location $PSScriptRoot
try {
    $env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
    & $Go build -trimpath -buildvcs=false '-ldflags=-s -w' -o $stage update.go update_manifest.go update_sources.go update_probe.go probe_main.go
    if ($LASTEXITCODE) { throw 'Probe build failed.' }
    $info = & $stage --meidios-update-probe-info
    $expected = '{"channel":"stable","platform":"windows-x64","product":"auralux","protocol":"Meidios.UpdateProbe.v1","running":"' + $version + '"}'
    if ($LASTEXITCODE -or $info -isnot [string] -or $info -cne $expected) { throw 'Probe does not match this player.' }
    $hash = (Get-FileHash -LiteralPath $stage -Algorithm SHA256).Hash
    $folder = [IO.Directory]::CreateDirectory((Join-Path $root "$version\$hash"))
    $dest = Join-Path $folder.FullName 'MeidiosUpdateProbe.exe'
    if (!(Test-Path -LiteralPath $dest)) { [IO.File]::Move($stage, $dest) }
    if ((Get-FileHash -LiteralPath $dest -Algorithm SHA256).Hash -ne $hash) { throw 'Probe archive mismatch.' }
    Write-Host "PROBE BUILD PASS auralux $version"
    Write-Output $dest
} finally {
    Pop-Location
    if (Test-Path -LiteralPath $stage -PathType Leaf) { Remove-Item -LiteralPath $stage }
}
