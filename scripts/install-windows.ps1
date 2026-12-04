<#
.SYNOPSIS
  droptrace 1-click installer for Windows 10/11 and Windows Server 2016+.
  Needs only the Windows PowerShell 5.1 that comes with Windows: no git, nothing else.

.DESCRIPTION
  From the extracted ZIP (GitHub: Code > Download ZIP), in PowerShell:
    powershell -ExecutionPolicy Bypass -File .\install-windows.ps1          asks a few questions
    powershell -ExecutionPolicy Bypass -File .\install-windows.ps1 -Mode Service -Target 1.1.1.1 -KeepDays 30
    powershell -ExecutionPolicy Bypass -File .\install-windows.ps1 -Uninstall [-Purge]

  Without downloading anything first (PowerShell as Administrator):
    & ([scriptblock]::Create((irm https://raw.githubusercontent.com/PaulTizzone/droptrace/main/scripts/install-windows.ps1))) -Mode Service

  -Mode Service       runs as SYSTEM in the background and starts with Windows (needs administrator)
  -Mode StartAtLogon  runs as you in the background, from when you sign in
  -Mode OnDemand      run "droptrace run" yourself when you want it

  Every option is passed to "droptrace install". Run "droptrace help" to see them all.
#>
[CmdletBinding()]
param(
    [string] $Mode,
    [Alias('Targets')] [string] $Target,
    [string] $PingEvery,
    [string] $PingTimeout,
    [string] $TraceEvery,
    [string] $TraceMaxHops,
    [string] $KeepDays,
    [string] $MaxLogSize,
    [string] $DiskMinFree,
    [string] $LogDir,
    [switch] $Yes,
    [switch] $Uninstall,
    [switch] $Purge
)

$ErrorActionPreference = 'Stop'
$Repo = 'PaulTizzone/droptrace'
$Branch = 'main'

# Use 64-bit PowerShell even if this was started from a 32-bit one
$PowerShellExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if ([Environment]::Is64BitOperatingSystem -and -not [Environment]::Is64BitProcess) {
    $PowerShellExe = Join-Path $env:SystemRoot 'Sysnative\WindowsPowerShell\v1.0\powershell.exe'
}

$engine = ''
if ($PSScriptRoot) { $engine = Join-Path $PSScriptRoot 'engine\DropTrace.ps1' }
if (-not $engine -or -not (Test-Path -LiteralPath $engine)) {
    # Running on its own (e.g. from irm): fetch the engine
    Write-Output "==> Downloading droptrace from github.com/$Repo"
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $tmp = Join-Path $env:TEMP ('droptrace-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp -Force | Out-Null
    $engine = Join-Path $tmp 'DropTrace.ps1'
    try {
        Invoke-WebRequest -UseBasicParsing -Uri "https://raw.githubusercontent.com/$Repo/$Branch/scripts/engine/DropTrace.ps1" -OutFile $engine
    } catch {
        Write-Error "The download failed: $($_.Exception.Message)"
        exit 1
    }
}
Unblock-File -LiteralPath $engine -ErrorAction SilentlyContinue

$engineArgs = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $engine)
if ($Uninstall) {
    $engineArgs += 'uninstall'
    if ($Purge) { $engineArgs += '-Purge' }
} else {
    $engineArgs += 'install'
    foreach ($name in 'Mode', 'Target', 'PingEvery', 'PingTimeout', 'TraceEvery', 'TraceMaxHops', 'KeepDays', 'MaxLogSize', 'DiskMinFree', 'LogDir') {
        # Skip empty values: Windows PowerShell 5.1 drops empty arguments, which would shift the rest
        if ($PSBoundParameters.ContainsKey($name) -and [string]$PSBoundParameters[$name]) { $engineArgs += @("-$name", [string]$PSBoundParameters[$name]) }
    }
    if ($Yes) { $engineArgs += '-Yes' }
}

& $PowerShellExe @engineArgs
$code = $LASTEXITCODE

# Started with right-click > Run with PowerShell: keep the window open to read the result
if ($PSBoundParameters.Count -eq 0 -and [Environment]::UserInteractive -and $Host.Name -eq 'ConsoleHost') {
    Write-Output ''
    Read-Host 'Press Enter to close' | Out-Null
}
exit $code
