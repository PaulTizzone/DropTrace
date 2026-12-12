<#
.SYNOPSIS
  droptrace 1-click installer for Windows 10/11 and Windows Server 2016+.
  Needs only the Windows PowerShell 5.1 that comes with Windows: no git, nothing else.

.DESCRIPTION
  From the extracted ZIP (GitHub: Code > Download ZIP), in PowerShell:
    powershell -ExecutionPolicy Bypass -File .\install-windows.ps1          asks a few questions
    powershell -ExecutionPolicy Bypass -File .\install-windows.ps1 -Mode Service -Target 1.1.1.1 -KeepDays 30
    powershell -ExecutionPolicy Bypass -File .\install-windows.ps1 -Uninstall [-Purge]

  This installer needs the ZIP extracted: it runs scripts\engine\DropTrace.ps1, and no
  published release ships the scripts while they're on hold for a rewrite (#20). Started
  without that folder, it stops and says so.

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
    [string] $LogsReadableBy,
    [switch] $Yes,
    [switch] $Uninstall,
    [switch] $Purge,
    [switch] $NoVerify
)

$ErrorActionPreference = 'Stop'
$Repo = 'PaulTizzone/droptrace'

# Use 64-bit PowerShell even if this was started from a 32-bit one
$PowerShellExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if ([Environment]::Is64BitOperatingSystem -and -not [Environment]::Is64BitProcess) {
    $PowerShellExe = Join-Path $env:SystemRoot 'Sysnative\WindowsPowerShell\v1.0\powershell.exe'
}

$engine = ''
$tmp = $null
# Leaves nothing behind in %TEMP%, however it ends.
function Exit-Install([int] $Code) {
    if ($tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue }
    exit $Code
}
if ($PSScriptRoot) { $engine = Join-Path $PSScriptRoot 'engine\DropTrace.ps1' }
if (-not $engine -or -not (Test-Path -LiteralPath $engine)) {
    # The engine ships with the scripts, not with a release (#69, #20), so there is
    # nothing to download here. Say how to get it instead of failing at a 404.
    Write-Error "The installer needs the scripts folder: it runs engine\DropTrace.ps1 from beside itself. Download the ZIP (GitHub: Code > Download ZIP), extract it, and run scripts\install-windows.ps1 from there."
    Exit-Install 1
}
Unblock-File -LiteralPath $engine -ErrorAction SilentlyContinue

$engineArgs = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $engine)
if ($Uninstall) {
    $engineArgs += 'uninstall'
    if ($Purge) { $engineArgs += '-Purge' }
} else {
    $engineArgs += 'install'
    foreach ($name in 'Mode', 'Target', 'PingEvery', 'PingTimeout', 'TraceEvery', 'TraceMaxHops', 'KeepDays', 'MaxLogSize', 'DiskMinFree', 'LogDir', 'LogsReadableBy') {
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
Exit-Install $code
