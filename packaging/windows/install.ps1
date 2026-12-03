<#
.SYNOPSIS
  Installs (or upgrades) droptrace from the latest GitHub release.

.DESCRIPTION
  Run in PowerShell as administrator:

    irm https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.ps1 | iex

  It picks the x64 or ARM64 MSI, checks it against the release's SHA256SUMS,
  installs the WebView2 Runtime if the dashboard needs it, and runs the MSI.
  To pass settings, run it as a script block:

    & ([scriptblock]::Create((irm https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.ps1))) -Settings @{ WEBHOOK_URL = 'https://ntfy.sh/your-topic' }

  For RMM tools (NinjaOne and others) use rmm/DropTrace-RMM.ps1 instead:
  it does this and more (status, logs, settings, uninstall) with exit codes.
#>
param(
    [hashtable] $Settings = @{},
    [switch] $NoTray
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { Write-Host 'Please run PowerShell as administrator (right-click > Run as administrator) and try again.' -ForegroundColor Yellow; return }

$arch = $env:PROCESSOR_ARCHITEW6432; if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
$arch = if ($arch -eq 'ARM64') { 'arm64' } else { 'x64' }

Write-Host 'Finding the latest release...'
$rel = Invoke-RestMethod -UseBasicParsing 'https://api.github.com/repos/PaulTizzone/droptrace/releases/latest' -Headers @{ 'User-Agent' = 'droptrace-installer' }
$asset = $rel.assets | Where-Object { $_.name -like "*-$arch.msi" } | Select-Object -First 1
$sums = $rel.assets | Where-Object { $_.name -eq 'SHA256SUMS' } | Select-Object -First 1
if (-not $asset -or -not $sums) { throw "The latest release ($($rel.tag_name)) is missing the $arch MSI or SHA256SUMS." }

$work = Join-Path $env:TEMP ('droptrace-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
try {
    $msi = Join-Path $work $asset.name
    Write-Host "Downloading $($asset.name)..."
    Invoke-WebRequest -UseBasicParsing $asset.browser_download_url -OutFile $msi
    Invoke-WebRequest -UseBasicParsing $sums.browser_download_url -OutFile (Join-Path $work 'SHA256SUMS')
    $want = Get-Content (Join-Path $work 'SHA256SUMS') | Where-Object { $_ -match [regex]::Escape($asset.name) + '$' } | ForEach-Object { ($_ -split '\s+')[0] } | Select-Object -First 1
    $got = (Get-FileHash -Algorithm SHA256 $msi).Hash
    if (-not $want -or $want.ToUpper() -ne $got.ToUpper()) { throw "The download's checksum doesn't match (expected $want, got $got). Nothing was installed." }
    Write-Host 'Checksum OK.'

    if (-not $NoTray) {
        $pv = (Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}' -Name pv -ErrorAction SilentlyContinue).pv
        if (-not $pv -or $pv -eq '0.0.0.0') {
            Write-Host 'Installing the Microsoft Edge WebView2 Runtime (the dashboard window uses it)...'
            $wv = Join-Path $work 'MicrosoftEdgeWebview2Setup.exe'
            Invoke-WebRequest -UseBasicParsing 'https://go.microsoft.com/fwlink/p/?LinkId=2124703' -OutFile $wv
            Start-Process -FilePath $wv -ArgumentList '/silent', '/install' -Wait | Out-Null
        }
    }

    $msiArgs = @('/i', "`"$msi`"", '/passive', '/norestart', "TRAY=$(if ($NoTray) { '0' } else { '1' })")
    foreach ($k in $Settings.Keys) { $msiArgs += "$($k.ToUpper())=`"$(([string]$Settings[$k]) -replace '"', '')`"" }
    Write-Host "Installing DropTrace $($rel.tag_name)..."
    $p = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $msiArgs -Wait -PassThru
    if ($p.ExitCode -notin 0, 3010) { throw "The installer failed (msiexec exit code $($p.ExitCode))." }
    Write-Host ''
    & "$env:ProgramFiles\DropTrace\droptrace.exe" status
    Write-Host "`nInstalled. Open 'DropTrace' from the Start menu for the dashboard." -ForegroundColor Green
} finally {
    Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}
