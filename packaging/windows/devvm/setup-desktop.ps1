<#
.SYNOPSIS
  Lets Claude run programs in the Windows development VM's visible desktop
  (issue #57). Not for test machines or installed systems.
.DESCRIPTION
  Run as administrator, as the account that signs in automatically (dtdev),
  over SSH or in a terminal. Safe to run again.
  - Copies run-in-desktop.ps1, desktop.ps1 and screenshot.ps1 to C:\dev\desktop,
    a folder only Administrators and SYSTEM can change (what is put there runs
    with administrator rights).
  - Registers the scheduled task DropTraceDesktop: runs run-in-desktop.ps1 as
    this account, only while it is signed in, with highest privileges, so the
    programs it starts show on the screen.
  - Turns off sleep, the display turning off, this account's screen saver
    and locking when idle or on waking, so the desktop stays there to be
    screenshotted.
  Auto sign-in itself is Sysinternals Autologon, set at the VM's console.
#>
$ErrorActionPreference = 'Stop'

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Run this as administrator.' }
$pwsh = "$env:ProgramFiles\PowerShell\7\pwsh.exe"
if (-not (Test-Path $pwsh)) { throw 'PowerShell 7 is missing: run setup-tools.ps1 first.' }

$dir = 'C:\dev\desktop'
Write-Host "== $dir (Administrators and SYSTEM only)"
New-Item -ItemType Directory -Force -Path $dir | Out-Null
icacls.exe $dir /inheritance:r /grant 'Administrators:(OI)(CI)F' /grant 'SYSTEM:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE) { throw "Setting $dir's permissions failed" }
foreach ($f in 'run-in-desktop.ps1', 'desktop.ps1', 'screenshot.ps1') {
    Copy-Item (Join-Path $PSScriptRoot $f) $dir -Force
}

Write-Host '== Scheduled task DropTraceDesktop'
$user = [Security.Principal.WindowsIdentity]::GetCurrent().Name   # $env:USERDOMAIN is wrong over SSH
$action = New-ScheduledTaskAction -Execute $pwsh `
    -Argument "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File $dir\run-in-desktop.ps1"
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Hours 1) `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName 'DropTraceDesktop' -Action $action -Principal $principal -Settings $settings -Force | Out-Null

Write-Host '== No sleep, display always on, no screen saver'
powercfg.exe /change standby-timeout-ac 0
powercfg.exe /change monitor-timeout-ac 0
powercfg.exe /change hibernate-timeout-ac 0
$desk = 'HKCU:\Control Panel\Desktop'
Set-ItemProperty $desk -Name ScreenSaveActive -Value '0'
Set-ItemProperty $desk -Name ScreenSaverIsSecure -Value '0'

Write-Host '== No lock when idle or on waking'
# "Require sign-in on wakeup": off.
powercfg.exe /setacvalueindex SCHEME_CURRENT SUB_NONE CONSOLELOCK 0
powercfg.exe /setactive SCHEME_CURRENT
# No machine inactivity limit (it locks the session).
Set-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System' -Name InactivityTimeoutSecs -Value 0 -Type DWord
# Dynamic lock (locks when a paired phone leaves): off.
Set-ItemProperty 'HKCU:\Software\Microsoft\Windows NT\CurrentVersion\Winlogon' -Name EnableGoodbye -Value 0 -Type DWord

Write-Host ''
Write-Host "Done. The task runs as $user once that account is signed in at the console (Autologon)."
