# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
<#
.SYNOPSIS
  droptrace RMM script (Windows): uninstall.
.DESCRIPTION
  Removes the droptrace scheduled task, program files and PATH entry. Logs and
  settings are kept unless Purge is set to yes.
  Settings: a -Purge parameter, a Purge environment / RMM script variable (yes/no),
  or the value below.
  Exit code: 0 = removed, 1 = failed, 2 = not installed.
  https://github.com/PaulTizzone/droptrace
#>
param([string] $Purge)

# ===== Settings ==========================================================================
$PurgeLogs = 'no'   # 'yes' also deletes the logs and settings
# =========================================================================================
if ($Purge) { $PurgeLogs = $Purge } elseif ($env:Purge) { $PurgeLogs = $env:Purge }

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

if ($PurgeLogs -match '^(y|yes|true|1)$') { Invoke-Engine uninstall -Purge } else { Invoke-Engine uninstall }
exit $LASTEXITCODE
