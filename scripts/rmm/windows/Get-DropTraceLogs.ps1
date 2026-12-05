# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
<#
.SYNOPSIS
  droptrace RMM script (Windows): collect logs.
.DESCRIPTION
  Prints recent dropouts and minutes with packet loss into the script output, and zips
  the logs for those days to a folder on the device, ready to send to an ISP.
  Settings: parameters, or environment / RMM script variables with the same names,
  or the values below.
  Exit code: 0 = collected, 1 = failed (e.g. no logs yet), 2 = not installed.
  https://github.com/PaulTizzone/droptrace
#>
[Diagnostics.CodeAnalysis.SuppressMessageAttribute('PSReviewUnusedParameter', '', Justification = 'Read by name with Get-Variable in the settings loop below')]
param([string] $Days, [string] $OutDir)

# ===== Settings ==========================================================================
$Settings = [ordered]@{
    Days   = '7'                                                # days of logs to collect
    OutDir = (Join-Path $env:ProgramData 'droptrace\collected')   # where the zip goes
}
# =========================================================================================
foreach ($name in @($Settings.Keys)) {
    $fromParam = Get-Variable -Name $name -ValueOnly -ErrorAction SilentlyContinue
    $fromEnv = [Environment]::GetEnvironmentVariable($name)
    if ($fromParam) { $Settings[$name] = [string]$fromParam } elseif ($fromEnv) { $Settings[$name] = $fromEnv }
}

# Use 64-bit PowerShell even when the RMM agent runs 32-bit
$PowerShellExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if ([Environment]::Is64BitOperatingSystem -and -not [Environment]::Is64BitProcess) {
    $PowerShellExe = Join-Path $env:SystemRoot 'Sysnative\WindowsPowerShell\v1.0\powershell.exe'
}
$Engine = Join-Path $(if ($env:ProgramW6432) { $env:ProgramW6432 } else { $env:ProgramFiles }) 'DropTrace\scripts\DropTrace.ps1'
if (-not (Test-Path -LiteralPath $Engine)) {
    Write-Output 'droptrace is not installed on this device. Run Install-DropTrace.ps1 first.'
    exit 2
}
function Invoke-Engine { & $PowerShellExe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $Engine @args }

New-Item -ItemType Directory -Path $Settings.OutDir -Force | Out-Null
$zip = Join-Path $Settings.OutDir ('droptrace-logs-{0}-{1}.zip' -f $env:COMPUTERNAME, (Get-Date).ToString('yyyyMMdd-HHmmss'))
Invoke-Engine collect -Days $Settings.Days -Out $zip
exit $LASTEXITCODE
