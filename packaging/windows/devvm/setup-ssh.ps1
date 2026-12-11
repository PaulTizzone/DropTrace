<#
.SYNOPSIS
  Lets the development container reach the Windows development VM over SSH
  (issue #57): key sign-in only, from one address only.
  Not for test machines or installed systems.
.DESCRIPTION
  Run once, as administrator, after setup-tools.ps1:
    powershell -ExecutionPolicy Bypass -File .\setup-ssh.ps1 -AllowFrom <dev container address> -PublicKey 'ssh-ed25519 AAAA... droptrace-dev-to-windev'
  Installs and starts OpenSSH Server (automatic start), makes PowerShell 7
  its shell, allows only the given key (administrators_authorized_keys,
  Administrators and SYSTEM only), turns off password and keyboard-interactive sign-in, and limits
  the firewall rule for port 22 to the given address. Safe to run again.
#>
param(
    [Parameter(Mandatory)] [ipaddress] $AllowFrom,
    [Parameter(Mandatory)] [ValidatePattern('^ssh-ed25519 \S+')] [string] $PublicKey
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'   # Windows PowerShell's progress bar makes downloads many times slower

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Run this as administrator.' }

$pwsh = "$env:ProgramFiles\PowerShell\7\pwsh.exe"
if (-not (Test-Path $pwsh)) { throw 'PowerShell 7 is missing: run setup-tools.ps1 first.' }

Write-Host '== OpenSSH Server'
$cap = Get-WindowsCapability -Online -Name 'OpenSSH.Server*'
if ($cap.State -ne 'Installed') { Add-WindowsCapability -Online -Name $cap.Name | Out-Null }
Set-Service sshd -StartupType Automatic
Start-Service sshd   # the first start writes C:\ProgramData\ssh\sshd_config

Write-Host '== PowerShell 7 as the SSH shell'
New-Item 'HKLM:\SOFTWARE\OpenSSH' -Force | Out-Null
New-ItemProperty 'HKLM:\SOFTWARE\OpenSSH' -Name DefaultShell -Value $pwsh -PropertyType String -Force | Out-Null

Write-Host '== The development container''s key'
$keys = 'C:\ProgramData\ssh\administrators_authorized_keys'
Set-Content -Path $keys -Value $PublicKey -Encoding ascii
icacls.exe $keys /inheritance:r /grant 'Administrators:F' /grant 'SYSTEM:F' | Out-Null
if ($LASTEXITCODE) { throw 'Setting the key file permissions failed' }

Write-Host '== Key sign-in only'
$conf = 'C:\ProgramData\ssh\sshd_config'
$text = Get-Content $conf -Raw
$text = $text -replace '(?m)^#?\s*PasswordAuthentication\s+\S+', 'PasswordAuthentication no'
if ($text -notmatch '(?m)^PasswordAuthentication no') { $text = "PasswordAuthentication no`r`n" + $text }
$text = $text -replace '(?m)^#?\s*PubkeyAuthentication\s+\S+', 'PubkeyAuthentication yes'
# Keyboard-interactive sign-in can ask for the password on Windows: off too.
$text = $text -replace '(?m)^#?\s*(KbdInteractiveAuthentication|ChallengeResponseAuthentication)\s+\S+\r?\n', ''
$text = "KbdInteractiveAuthentication no`r`n" + $text
Set-Content -Path $conf -Value $text -Encoding ascii -NoNewline

Write-Host "== Firewall: port 22 from $AllowFrom only"
Get-NetFirewallRule -Name 'OpenSSH-Server-In-TCP' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
Get-NetFirewallRule -Name 'DropTrace-DevVM-SSH' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -Name 'DropTrace-DevVM-SSH' -DisplayName 'SSH from the DropTrace development container' `
    -Direction Inbound -Protocol TCP -LocalPort 22 -RemoteAddress $AllowFrom.ToString() -Action Allow -Profile Any | Out-Null

Restart-Service sshd
Write-Host ''
Get-Service sshd | Format-Table Name, Status, StartType -AutoSize
Write-Host "Done. This VM's addresses (give Paul's reserved one to Claude):"
Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -notlike '127.*' } | ForEach-Object { "  $($_.IPAddress)" }
