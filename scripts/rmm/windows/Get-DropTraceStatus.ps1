# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
<#
.SYNOPSIS
  droptrace RMM script (Windows): status, with an optional NinjaOne custom field.
.DESCRIPTION
  Shows whether droptrace is running, today's dropouts and the last minute's summary.
  Optionally writes a one-line status to a NinjaOne custom field.
  Exit code: 0 = running, 1 = not running (useful as an alert condition), 2 = not installed.
  https://github.com/PaulTizzone/droptrace
#>
param([string] $NinjaCustomField)

# ===== Settings ==========================================================================
# NinjaOne only: the name of a text custom field to write the status to,
# e.g. 'dropTraceStatus'. Leave empty to skip. (Can also be set as a script variable.)
$NinjaField = ''
# =========================================================================================

if ($NinjaCustomField) { $NinjaField = $NinjaCustomField }
elseif ($env:NinjaCustomField) { $NinjaField = $env:NinjaCustomField }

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

Invoke-Engine status
$code = $LASTEXITCODE

if ($NinjaField) {
    $line = (Invoke-Engine status -Short | Out-String).Trim()
    $cli = Join-Path $env:ProgramData 'NinjaRMMAgent\ninjarmm-cli.exe'
    if (Get-Command Ninja-Property-Set -ErrorAction SilentlyContinue) {
        Ninja-Property-Set $NinjaField $line
        Write-Output "NinjaOne field '$NinjaField' set to: $line"
    } elseif (Test-Path -LiteralPath $cli) {
        & $cli set $NinjaField $line | Out-Null
        Write-Output "NinjaOne field '$NinjaField' set to: $line"
    } else {
        Write-Output "NinjaOne field skipped: this isn't running under the NinjaOne agent."
    }
}
exit $code
