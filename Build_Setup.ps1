param([string]$OutputDir = (Join-Path $PSScriptRoot 'dist'), [string]$Compiler, [string]$Go, [string]$LocalRuntimeDir)
$ErrorActionPreference = 'Stop'
function Assert-AuraluxFileVersion([string]$Path, [string]$Expected) {
    $info = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($Path)
    $actual = ($info.FileMajorPart, $info.FileMinorPart, $info.FileBuildPart, $info.FilePrivatePart) -join '.'
    if ($actual -ne "$Expected.0") { throw "Unexpected version $actual for $Path" }
}
if (!$Go) {
    $command = Get-Command go -ErrorAction SilentlyContinue
    if ($command) { $Go = $command.Source } else { $Go = Join-Path $PSScriptRoot '..\.build-tools\go\bin\go.exe' }
}
if (!$Compiler) {
    $Compiler = @((Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe'), (Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 6\ISCC.exe'), (Join-Path $env:ProgramFiles 'Inno Setup 6\ISCC.exe')) | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
}
if (!$Compiler) { throw 'Install Inno Setup 6.5 or newer, or specify -Compiler.' }
$runtimeArgs = @()
if ($LocalRuntimeDir) {
    $runtimeArgs += "/DLocalRuntimeDir=$((Resolve-Path -LiteralPath $LocalRuntimeDir).Path)"
}
$version = [regex]::Match((Get-Content (Join-Path $PSScriptRoot 'update.go') -Raw), '(?m)^const appVersion = "(\d+\.\d+\.\d+)"').Groups[1].Value
if (!$version -or !(Test-Path (Join-Path $PSScriptRoot "docs\releases\v$version.md"))) { throw 'Version or matching release notes missing.' }
$payload = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ('AuraluxBuild-' + [guid]::NewGuid()))
$out = [IO.Directory]::CreateDirectory($OutputDir).FullName
Push-Location $PSScriptRoot
try {
    $env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
    $exe = Join-Path $payload.FullName 'AuraluxPlayer.exe'
    & $Go build -trimpath -buildvcs=false '-ldflags=-H=windowsgui -s -w -X main.installMode=installed' -o $exe .
    if ($LASTEXITCODE) { throw 'Go build failed.' }
    $probe = & "$PSScriptRoot\Build_UpdateProbe.ps1" -Go $Go -Archive (Join-Path $out 'update-probes')
    Write-Host "Native verification program (outside payload): $probe"
    & "$PSScriptRoot\Embed_Windows_Icon.ps1" -ExePath $exe -IconPath "$PSScriptRoot\Auralux.ico"
    Assert-AuraluxFileVersion $exe $version
    & $Compiler '/Qp' "/DAppVersion=$version" "/DPayload=$($payload.FullName)" @runtimeArgs "/O$($payload.FullName)" "$PSScriptRoot\installer\AuraluxPlayer.iss"
    if ($LASTEXITCODE) { throw 'Inno Setup failed.' }
    $name = "AuraluxPlayer-$version-windows-x64-setup.exe"
    $built = Join-Path $payload.FullName $name
    Assert-AuraluxFileVersion $built $version
    $destination = Join-Path $out $name
    $expected = (Get-FileHash -LiteralPath $built -Algorithm SHA256).Hash
    Copy-Item -LiteralPath $built -Destination $destination -Force
    if ((Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash -ne $expected) {
        throw "SHA-256 verification failed: $destination"
    }
    $oldChecksum = "$destination.sha256"
    if (Test-Path -LiteralPath $oldChecksum -PathType Leaf) { Remove-Item -LiteralPath $oldChecksum }
    Write-Host "Verified SHA-256: $expected"
    Write-Output $destination
} finally {
    Pop-Location
    if (Test-Path -LiteralPath $exe) { Remove-Item -LiteralPath $exe }
    if ($name -and (Test-Path -LiteralPath (Join-Path $payload.FullName $name))) { Remove-Item -LiteralPath (Join-Path $payload.FullName $name) }
    if (!$payload.GetFileSystemInfos().Count) { $payload.Delete() }
}
