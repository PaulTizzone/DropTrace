<#
.SYNOPSIS
  Builds droptrace for one architecture: the programs, DropTrace's MSI,
  the Viewer's MSI and a portable ZIP. GitHub Actions runs this for each release; it also
  works on any Windows PC with Go and the .NET SDK installed.
.EXAMPLE
  .\packaging\windows\build.ps1 -Version v1.0.0 -Arch x64
  .\packaging\windows\build.ps1 -Version v1.0.0 -Arch arm64
.EXAMPLE
  .\packaging\windows\build.ps1 -Version v0.13.0 -TestRelease
  Programs that trust packaging/testrelease's key and ask it for releases, to
  test updates with (see make.sh there). Never for a real release.
#>
param(
    [string] $Version = 'v0.0.0-dev',
    [ValidateSet('x64', 'arm64')] [string] $Arch = 'x64',
    [string] $OutDir = 'dist',
    [switch] $TestRelease
)
$ErrorActionPreference = 'Stop'
Set-Location (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent)   # the repo root

$goarch = @{ x64 = 'amd64'; arm64 = 'arm64' }[$Arch]
$bin = Join-Path $OutDir "bin-$Arch"
New-Item -ItemType Directory -Force -Path $bin | Out-Null

# The MSI's version must be numbers only: v0.2.1 -> 0.2.1
$msiVersion = ($Version.TrimStart('v') -split '[-+]')[0]
if ($msiVersion -notmatch '^\d+\.\d+\.\d+$') { $msiVersion = '0.0.0' }

Write-Host "Building $Version for $Arch"
$env:CGO_ENABLED = '0'
$ld = "-s -w -X main.version=$Version"
# The Configurator's WebAssembly, compressed, which droptrace.exe carries for
# "droptrace configurator --out" (as configurator/build.sh does on Linux).
$saved = 'cmd\droptrace\web\configurator-saved'
New-Item -ItemType Directory -Force -Path $saved | Out-Null
$env:GOOS = 'js'; $env:GOARCH = 'wasm'
go build -trimpath -ldflags "$ld" -o "$OutDir\droptrace.wasm" ./cmd/droptrace
if ($LASTEXITCODE) { throw 'go build (Configurator) failed' }
$from = [IO.File]::OpenRead((Resolve-Path "$OutDir\droptrace.wasm").Path)
$to = [IO.File]::Create((Join-Path (Resolve-Path $saved).Path 'droptrace.wasm.gz'))
$gz = New-Object IO.Compression.GZipStream($to, [IO.Compression.CompressionLevel]::Optimal)
try { $from.CopyTo($gz) } finally { $gz.Dispose(); $to.Dispose(); $from.Dispose() }
Remove-Item "$OutDir\droptrace.wasm"
$goroot = go env GOROOT
$wasmExec = 'lib', 'misc' | ForEach-Object { "$goroot\$_\wasm\wasm_exec.js" } | Where-Object { Test-Path $_ } | Select-Object -First 1
Copy-Item -Force $wasmExec $saved

$env:GOOS = 'windows'; $env:GOARCH = $goarch
go build -trimpath -tags $(if ($TestRelease) { 'configurator,testrelease' } else { 'configurator' }) -ldflags "$ld" -o "$bin\droptrace.exe" ./cmd/droptrace
if ($LASTEXITCODE) { throw 'go build (service) failed' }
# The tray app is the same program built as a Windows app (no console window)
# that opens the tray by default.
$trayTags = @(if ($TestRelease) { '-tags', 'testrelease' })
go build -trimpath @trayTags -ldflags "$ld -H=windowsgui -X main.defaultCommand=tray" -o "$bin\droptrace-gui.exe" ./cmd/droptrace
if ($LASTEXITCODE) { throw 'go build (tray) failed' }
# The DropTrace Viewer: the same program again, opening the Viewer by default.
# Not in DropTrace's MSI: it has its own (below), and runs portable too.
go build -trimpath -ldflags "$ld -H=windowsgui -X main.defaultCommand=viewer" -o "$bin\droptrace-viewer.exe" ./cmd/droptrace
if ($LASTEXITCODE) { throw 'go build (viewer) failed' }
Remove-Item Env:GOOS, Env:GOARCH

# The icon, drawn by the program itself.
go run ./cmd/droptrace icon --out "$OutDir\app.ico"
if ($LASTEXITCODE) { throw 'making the icon failed' }

# WebView2Loader.dll: Microsoft's small redistributable loader for WebView2,
# from the official NuGet package, at a fixed version, and only if it carries
# Microsoft's valid signature. To update it, change the version here.
$WebView2Version = '1.0.4370.26'
$nuget = Join-Path $OutDir "webview2-nuget-$WebView2Version"
if (-not (Test-Path "$nuget\runtimes")) {
    Write-Host "Downloading the WebView2 SDK $WebView2Version from nuget.org"
    $zip = Join-Path $OutDir "webview2-$WebView2Version.zip"
    Invoke-WebRequest -UseBasicParsing -Uri "https://www.nuget.org/api/v2/package/Microsoft.Web.WebView2/$WebView2Version" -OutFile $zip
    Expand-Archive -Force $zip $nuget
}
$loader = "$nuget\runtimes\win-$Arch\native\WebView2Loader.dll"
$sig = Get-AuthenticodeSignature -LiteralPath $loader
if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.Subject -notmatch '(^|,\s*)O=Microsoft Corporation(,|$)') {
    throw "WebView2Loader.dll isn't validly signed by Microsoft ($($sig.Status)); not using it"
}
Copy-Item -Force $loader $bin

Set-Content -Encoding ASCII "$bin\installed-by-msi.txt" "Installed by the DropTrace MSI. Remove it in Apps & features."
Copy-Item -Force LICENSE "$bin\LICENSE.txt"
Copy-Item -Force NOTICE "$bin\NOTICE.txt"
foreach ($f in 'droptrace', 'events', 'report', 'secrets') { Copy-Item -Force "$f.conf" "$bin\$f.conf.example" }

$msi = Join-Path $OutDir "DropTrace-$Version-$Arch.msi"
wix build packaging\windows\droptrace.wxs -arch $Arch -ext WixToolset.Util.wixext `
    -d "Version=$msiVersion" -d "BinDir=$bin" -d "IconFile=$OutDir\app.ico" -o $msi
if ($LASTEXITCODE) { throw 'wix build failed' }
# The Viewer's own MSI (#112): per-user by default, or for everyone with ALLUSERS=1.
# Its name mustn't end in -<arch>.msi: DropTrace v0.7 and older update from any file that does.
$viewerMsi = Join-Path $OutDir "DropTrace-Viewer-$Version-$Arch-setup.msi"
wix build packaging\windows\droptrace-viewer.wxs -arch $Arch `
    -d "Version=$msiVersion" -d "BinDir=$bin" -d "IconFile=$OutDir\app.ico" -o $viewerMsi
if ($LASTEXITCODE) { throw 'wix build (Viewer) failed' }

# Portable ZIP: the two programs and the loader, for use without installing.
$zipOut = Join-Path $OutDir "DropTrace-$Version-$Arch.zip"
$stage = Join-Path $OutDir "zip-$Arch"
New-Item -ItemType Directory -Force -Path $stage | Out-Null
Copy-Item -Force "$bin\droptrace.exe", "$bin\droptrace-gui.exe", "$bin\WebView2Loader.dll", "$bin\LICENSE.txt", "$bin\NOTICE.txt", "$bin\droptrace.conf.example", "$bin\events.conf.example", "$bin\report.conf.example", "$bin\secrets.conf.example" $stage
Compress-Archive -Force -Path "$stage\*" -DestinationPath $zipOut
# A bare copy of the program too, for scripts that only need the CLI.
Copy-Item -Force "$bin\droptrace.exe" (Join-Path $OutDir "droptrace-windows-$goarch.exe")
Copy-Item -Force "$bin\droptrace-viewer.exe" (Join-Path $OutDir "droptrace-viewer-windows-$goarch.exe")
Write-Host "Built $msi, $viewerMsi and $zipOut"
