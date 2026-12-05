<#
.SYNOPSIS
  Installs (or upgrades) droptrace from the latest GitHub release.

.DESCRIPTION
  Run in PowerShell as administrator:

    irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1 | iex

  It picks the x64 or ARM64 MSI, checks it against the release's SHA256SUMS,
  installs the WebView2 Runtime if the dashboard needs it, and runs the MSI.
  To pass settings, run it as a script block:

    & ([scriptblock]::Create((irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1))) -Settings @{ WEBHOOK_URL = 'https://ntfy.sh/your-topic' }

  For RMM tools (NinjaOne and others) use DropTrace-RMM.ps1 instead (from the
  release, or packaging/windows/ in the repo):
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
$rel = Invoke-RestMethod -UseBasicParsing -Uri 'https://api.github.com/repos/PaulTizzone/droptrace/releases/latest' -Headers @{ 'User-Agent' = 'droptrace-installer' }
$asset = $rel.assets | Where-Object { $_.name -like "*-$arch.msi" } | Select-Object -First 1
$sums = $rel.assets | Where-Object { $_.name -eq 'SHA256SUMS' } | Select-Object -First 1
if (-not $asset -or -not $sums) { throw "The latest release ($($rel.tag_name)) is missing the $arch MSI or SHA256SUMS." }

# A download folder only SYSTEM and Administrators can change, so nothing else
# running on the machine can swap a file between checking it and running it.
function Lock-Folder([string] $Path) {
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true, $false)
    foreach ($sid in 'S-1-5-18', 'S-1-5-32-544') {
        $id = New-Object System.Security.Principal.SecurityIdentifier($sid)
        $acl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule($id, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow')))
    }
    $acl.SetOwner((New-Object System.Security.Principal.SecurityIdentifier('S-1-5-32-544')))
    Set-Acl -LiteralPath $Path -AclObject $acl
}

# Microsoft's WebView2 bootstrapper must carry a valid Microsoft signature.
function Test-MicrosoftSigned([string] $Path) {
    $sig = Get-AuthenticodeSignature -LiteralPath $Path
    return ($sig.Status -eq 'Valid' -and $sig.SignerCertificate -and $sig.SignerCertificate.Subject -match '(^|,\s*)O=Microsoft Corporation(,|$)')
}

$work = Join-Path $env:TEMP ('droptrace-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
Lock-Folder $work
try {
    $msi = Join-Path $work $asset.name
    Write-Host "Downloading $($asset.name)..."
    Invoke-WebRequest -UseBasicParsing -Uri $asset.browser_download_url -OutFile $msi
    Invoke-WebRequest -UseBasicParsing -Uri $sums.browser_download_url -OutFile (Join-Path $work 'SHA256SUMS')
    $want = Get-Content (Join-Path $work 'SHA256SUMS') | Where-Object { $_ -match [regex]::Escape($asset.name) + '$' } | ForEach-Object { ($_ -split '\s+')[0] } | Select-Object -First 1
    $got = (Get-FileHash -Algorithm SHA256 $msi).Hash
    if (-not $want -or $want.ToUpper() -ne $got.ToUpper()) { throw "The download's checksum doesn't match (expected $want, got $got). Nothing was installed." }
    Write-Host 'Checksum OK.'

    if (-not $NoTray) {
        $pv = $null
        foreach ($k in 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}',
                       'HKLM:\SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}') {
            $v = (Get-ItemProperty $k -Name pv -ErrorAction SilentlyContinue).pv
            if ($v -and $v -ne '0.0.0.0') { $pv = $v }
        }
        if (-not $pv) {
            Write-Host 'Installing the Microsoft Edge WebView2 Runtime (the dashboard window uses it)...'
            $wv = Join-Path $work 'MicrosoftEdgeWebview2Setup.exe'
            Invoke-WebRequest -UseBasicParsing -Uri 'https://go.microsoft.com/fwlink/p/?LinkId=2124703' -OutFile $wv
            if (-not (Test-MicrosoftSigned $wv)) {
                Write-Warning 'The WebView2 installer is not signed by Microsoft, so it was not run. DropTrace works without it; only the dashboard window needs it.'
            } else {
                $wp = Start-Process -FilePath $wv -ArgumentList '/silent', '/install' -Wait -PassThru
                if ($wp.ExitCode -ne 0) { Write-Warning "The WebView2 installer returned $($wp.ExitCode). DropTrace works without it; only the dashboard window needs it." }
            }
        }
    }

    $msiArgs = @('/i', "`"$msi`"", '/passive', '/norestart', "TRAY=$(if ($NoTray) { '0' } else { '1' })")
    # Secrets (WEBHOOK_URL, WEB_PASSWORD) never go on msiexec's command line,
    # which EDR tools and process auditing record: they're piped to
    # `droptrace set --stdin` after the install instead.
    $secrets = @()
    foreach ($k in $Settings.Keys) {
        $key = ([string]$k).ToUpper().Trim(); $val = [string]$Settings[$k]
        if ($val.Contains('"')) { throw "The value of $key contains a double quote (`"), which settings can't hold." }
        if (@('WEBHOOK_URL', 'WEB_PASSWORD') -contains $key) { $secrets += "$key=$val"; continue }
        $msiArgs += "$key=`"$val`""
    }
    Write-Host "Installing DropTrace $($rel.tag_name)..."
    $p = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $msiArgs -Wait -PassThru
    if ($p.ExitCode -notin 0, 3010) { throw "The installer failed (msiexec exit code $($p.ExitCode))." }
    $exe = "$env:ProgramFiles\DropTrace\droptrace.exe"
    if ($secrets) {
        $OutputEncoding = New-Object System.Text.UTF8Encoding($false)
        ($secrets -join "`n") | & $exe set --stdin
        if ($LASTEXITCODE) { Write-Warning 'Saving WEBHOOK_URL / WEB_PASSWORD failed; set them with: droptrace set --stdin' }
    }
    Write-Host ''
    & $exe status
    Write-Host "`nInstalled. Open 'DropTrace' from the Start menu for the dashboard." -ForegroundColor Green
} finally {
    Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}
