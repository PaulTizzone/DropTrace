<#
.SYNOPSIS
  Sets up the Windows development VM (issue #57): installs the tools
  Claude builds and tests DropTrace with, then prints each tool's version.
  Not for test machines or installed systems.
.DESCRIPTION
  Run once, as administrator, in Windows PowerShell or PowerShell 7:
    powershell -ExecutionPolicy Bypass -File .\setup-tools.ps1
  Safe to run again: what is already installed is skipped.
  Installs Git, Go (the release's version, checksum-checked), PowerShell 7,
  the .NET 8 SDK and WiX 5.0.2 with the Util extension (as release.yml does).
  Also sets git's line endings to stay as committed and enables long paths.
#>
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'   # Windows PowerShell's progress bar makes downloads many times slower

$GoVersion = '1.27.5'   # as release.yml
$GoMsiSha256 = 'aa4ca18ae9a33bf7b2ef598cd761df627b8b20f1eca38b9e45ea57e65fd3d164'
$WixVersion = '5.0.2'   # as release.yml

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Run this as administrator.' }

function Update-PathFromRegistry {
    $machine = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    $user = [Environment]::GetEnvironmentVariable('Path', 'User')
    $env:Path = "$machine;$user"
}

function Install-Winget([string] $Id, [switch] $Force) {
    Write-Host "== $Id"
    # --source winget: the normal installer, not a Microsoft Store copy.
    $more = @(); if ($Force) { $more += '--force' }
    winget install --id $Id --exact --source winget --silent --accept-package-agreements --accept-source-agreements --scope machine @more
    # -1978335189: already installed and no newer version
    if ($LASTEXITCODE -and $LASTEXITCODE -ne -1978335189) { throw "winget install $Id failed ($LASTEXITCODE)" }
}

$Pwsh = "$env:ProgramFiles\PowerShell\7\pwsh.exe"   # setup-ssh.ps1 makes this the SSH shell

if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
    throw 'winget is missing: update "App Installer" from the Microsoft Store, then run this again.'
}

Install-Winget 'Git.Git'
Install-Winget 'Microsoft.PowerShell'
if (-not (Test-Path $Pwsh)) {
    # winget counted another copy (such as the Store's) as installed.
    Install-Winget 'Microsoft.PowerShell' -Force
    if (-not (Test-Path $Pwsh)) {
        throw "PowerShell 7 is not at $Pwsh. Install the x64 MSI from https://aka.ms/powershell-release?tag=stable, then run this again."
    }
}
Install-Winget 'Microsoft.DotNet.SDK.8'
Update-PathFromRegistry

# Go: the exact release version from go.dev, checked against its published checksum.
$haveGo = (Get-Command go -ErrorAction SilentlyContinue) -and ((go version) -match "go$GoVersion ")
if (-not $haveGo) {
    Write-Host "== Go $GoVersion"
    $msi = Join-Path $env:TEMP "go$GoVersion.windows-amd64.msi"
    Invoke-WebRequest "https://go.dev/dl/go$GoVersion.windows-amd64.msi" -OutFile $msi -UseBasicParsing
    if ((Get-FileHash $msi -Algorithm SHA256).Hash -ne $GoMsiSha256) { throw 'Go installer checksum does not match.' }
    $p = Start-Process msiexec.exe -ArgumentList '/i', "`"$msi`"", '/qn', '/norestart' -Wait -PassThru
    if ($p.ExitCode) { throw "Go install failed ($($p.ExitCode))" }
    Remove-Item $msi
    Update-PathFromRegistry
}

# WiX, as a .NET global tool for this account (dtdev), as release.yml does.
Write-Host "== WiX $WixVersion"
$tools = dotnet tool list --global
$wixHave = $tools -match "^wix\s+$([regex]::Escape($WixVersion))\s"
if (-not $wixHave) {
    # Only when another version is there: Windows PowerShell turns a native
    # command's redirected error output into a stopping error.
    if ($tools -match '^wix\s') { dotnet tool uninstall --global wix | Out-Null }
    dotnet tool install --global wix --version $WixVersion
    if ($LASTEXITCODE) { throw 'WiX install failed' }
}
$env:Path += ";$env:USERPROFILE\.dotnet\tools"
wix extension add -g "WixToolset.Util.wixext/$WixVersion"
if ($LASTEXITCODE) { throw 'WiX Util extension install failed' }

# Keep line endings as committed: tests compare generated files byte for byte.
git config --global core.autocrlf false
# Go's caches and test folders can pass Windows' 260-character limit.
Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem' -Name LongPathsEnabled -Value 1 -Type DWord
git config --global core.longpaths true

Write-Host ''
Write-Host '== Versions'
git --version
go version
& $Pwsh -NoProfile -Command '"PowerShell $($PSVersionTable.PSVersion)"'
Write-Host ".NET SDK $(dotnet --version)"
Write-Host "WiX $(wix --version)"
wix extension list -g
Write-Host "git core.autocrlf = $(git config --global core.autocrlf)"
$webview = Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}' -ErrorAction SilentlyContinue
if ($webview) { Write-Host "WebView2 $($webview.pv)" } else { Write-Warning 'WebView2 runtime not found' }
Write-Host ''
Write-Host 'Done. Next: setup-ssh.ps1.'
