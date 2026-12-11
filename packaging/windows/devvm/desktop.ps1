<#
.SYNOPSIS
  Runs PowerShell in the Windows development VM's visible desktop, from SSH
  (issue #57). Not for test machines or installed systems.
.DESCRIPTION
  Programs started over SSH have no screen. This writes the command to
  C:\dev\desktop\job.ps1, starts the DropTraceDesktop task (which runs it as
  the signed-in account), waits, then prints its output and exits with its
  exit code. To leave a program running (the tray app, a window), start it
  with Start-Process in the command.
.EXAMPLE
  desktop.ps1 'Start-Process C:\dev\droptrace\dist\bin-x64\droptrace-gui.exe'
  desktop.ps1 -Screenshot C:\dev\desktop\shot.png
#>
param(
    [Parameter(Position = 0)] [string] $Command,
    [string] $Screenshot,
    [int] $TimeoutSeconds = 300
)
$ErrorActionPreference = 'Stop'
$dir = 'C:\dev\desktop'

if ($Screenshot) { $Command = "& '$dir\screenshot.ps1' -Path '$Screenshot'" }
if (-not $Command) { throw 'Give a command, or -Screenshot PATH.' }

# The task only runs while its account is signed in at the console.
$me = $env:USERNAME
$signedIn = Get-Process explorer -IncludeUserName -ErrorAction SilentlyContinue |
    Where-Object { $_.UserName -like "*\$me" }
if (-not $signedIn) { throw "$me isn't signed in at the VM's console: check Autologon." }

Remove-Item "$dir\job.done", "$dir\job.log" -ErrorAction SilentlyContinue
Set-Content "$dir\job.ps1" $Command -Encoding utf8
schtasks.exe /run /tn DropTraceDesktop | Out-Null
if ($LASTEXITCODE) { throw 'Starting the DropTraceDesktop task failed (is setup-desktop.ps1 run?)' }

$deadline = (Get-Date).AddSeconds($TimeoutSeconds)
while (-not (Test-Path "$dir\job.done")) {
    if ((Get-Date) -gt $deadline) { throw "No result after $TimeoutSeconds s (the task may still be running)." }
    Start-Sleep -Milliseconds 250
}
if (Test-Path "$dir\job.log") { Get-Content "$dir\job.log" }
exit [int](Get-Content "$dir\job.done")
