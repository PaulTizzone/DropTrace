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
  This fetches the engine from release v0.2.0-alpha (the last with the scripts in it
  while they're on hold for a rewrite) and checks it against its
  SHA256SUMS (-NoVerify skips the check; not recommended).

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
    # Running on its own (e.g. from irm): fetch the engine from the last
    # release with the scripts in it (they're on hold for a rewrite), and check it against the release's checksums.
    $ScriptsRelease = 'v0.2.0-alpha'
    Write-Output "==> Downloading droptrace from release $ScriptsRelease on github.com/$Repo"
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $tmp = Join-Path $env:TEMP ('droptrace-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp -Force | Out-Null
    $engine = Join-Path $tmp 'DropTrace.ps1'
    $base = "https://github.com/$Repo/releases/download/$ScriptsRelease"
    try {
        Invoke-WebRequest -UseBasicParsing -Uri "$base/DropTrace.ps1" -OutFile $engine
    } catch {
        Write-Error "The download failed: $($_.Exception.Message). If no release has been published yet, download the repo and run scripts\install-windows.ps1 from it."
        Exit-Install 1
    }
    if (-not $NoVerify) {
        $sums = Join-Path $tmp 'SHA256SUMS'
        try {
            Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile $sums
        } catch {
            Write-Error "The checksums (SHA256SUMS) couldn't be downloaded, so the download can't be checked. -NoVerify installs anyway (not recommended)."
            Exit-Install 1
        }
        $want = Get-Content $sums | Where-Object { $_ -match '\s\*?DropTrace\.ps1$' } | ForEach-Object { ($_ -split '\s+')[0] } | Select-Object -First 1
        $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $engine).Hash
        if (-not $want -or $want.ToUpper() -ne $got.ToUpper()) {
            Write-Error "DropTrace.ps1 doesn't match the release's SHA256SUMS, so it wasn't run. Try again; -NoVerify installs anyway (not recommended)."
            Exit-Install 1
        }
        Write-Output '==> Checksum OK'
    }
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
