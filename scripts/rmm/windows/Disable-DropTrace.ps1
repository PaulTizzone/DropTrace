# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
<#
.SYNOPSIS
  droptrace RMM script (Windows): turn off.
.DESCRIPTION
  Stops the droptrace SYSTEM task and stops it starting with Windows. Logs and
  settings are kept; turn it back on with Enable-DropTrace.ps1.
  Run as SYSTEM or an administrator. No settings.
  Exit code: 0 = turned off, 1 = failed, 2 = not installed.
  https://github.com/PaulTizzone/droptrace
#>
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

Invoke-Engine off
exit $LASTEXITCODE
