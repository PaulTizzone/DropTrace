<#
.SYNOPSIS
  Installs (or upgrades) droptrace from the latest GitHub release, or the one -Version names.

.DESCRIPTION
  Run in PowerShell as administrator:

    irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1 | iex

  It picks the x64 or ARM64 MSI, checks the release's SHA256SUMS is signed with
  DropTrace's release key and the MSI matches it, installs the WebView2
  Runtime if the dashboard needs it, and runs the MSI.
  To pass settings, run it as a script block:

    & ([scriptblock]::Create((irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1))) -Settings @{ ALERT_1_TYPE = 'ntfy'; ALERT_1_URL = 'https://ntfy.sh/your-topic' }

  -Version installs that release instead of the latest. Only its X.Y.Z counts
  (0.4.0 finds v0.4.0-beta); a whole tag picks between two with the same X.Y.Z.
  Windows doesn't install an older version over a newer one, so that's refused
  before anything is downloaded:

    & ([scriptblock]::Create((irm https://github.com/PaulTizzone/droptrace/releases/latest/download/install.ps1))) -Version 0.4.0

  For RMM tools (NinjaOne and others), deploy the MSI with the tool's own
  software deployment instead (docs/hardening.md).
#>
param(
    [hashtable] $Settings = @{},
    [switch] $NoTray,
    [string] $Version
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

# The public key that signs each release's SHA256SUMS (as SHA256SUMS.sig).
# The same as cmd/droptrace/release-key.pem: a test checks.
$ReleaseKey = @'
-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAErk0mPGJsq5mCwI0CsnMszp/UDq5a
7ukdWQZvDuDdCKTPWp0vVqOP4XVRayvM2Yygsg9ewwQ0Z3eeOrU+rGH7iA==
-----END PUBLIC KEY-----
'@

# Test-SumsSignature says whether Signature (ECDSA P-256 over SHA-256, in the
# DER form openssl writes) signs Sums with the P-256 public key in KeyPem.
# Written for Windows PowerShell 5.1 as well as PowerShell 7, so it builds the
# key and the signature for Windows' own ECDSA by hand. CI tests it
# (packaging/windows/test-install-ps1.ps1).
function Test-SumsSignature([byte[]] $Sums, [byte[]] $Signature, [string] $KeyPem) {
    # A P-256 public key is this 27-byte header, then the point's X and Y.
    $der = [Convert]::FromBase64String((($KeyPem -replace '-----[A-Z ]+-----', '') -replace '\s', ''))
    $head = -join ($der[0..26] | ForEach-Object { $_.ToString('x2') })
    if ($der.Length -ne 91 -or $head -ne '3059301306072a8648ce3d020106082a8648ce3d03010703420004') { throw 'The release key is not an ECDSA P-256 public key.' }
    # BCRYPT_ECCKEY_BLOB: "ECS1", the key length (32), X, Y.
    $blob = [byte[]](@(0x45, 0x43, 0x53, 0x31, 32, 0, 0, 0) + $der[27..90])
    $key = [Security.Cryptography.CngKey]::Import($blob, [Security.Cryptography.CngKeyBlobFormat]::EccPublicBlob)
    # The signature: SEQUENCE { INTEGER r, INTEGER s }, which Windows wants as r and s, 32 bytes each.
    $s = $Signature
    if (-not $s -or $s.Length -lt 8 -or $s[0] -ne 0x30 -or $s[1] -ne $s.Length - 2) { return $false }
    $raw = New-Object byte[] 64
    $i = 2
    foreach ($at in 0, 32) {
        if ($i + 2 -gt $s.Length -or $s[$i] -ne 0x02) { return $false }
        $n = [int]$s[$i + 1]; $i += 2
        if ($n -lt 1 -or $i + $n -gt $s.Length) { return $false }
        $from = $i; $len = $n
        while ($len -gt 1 -and $s[$from] -eq 0) { $from++; $len-- }
        if ($len -gt 32) { return $false }
        [Array]::Copy($s, $from, $raw, $at + 32 - $len, $len)
        $i += $n
    }
    if ($i -ne $s.Length) { return $false }
    $hash = [Security.Cryptography.SHA256]::Create().ComputeHash($Sums)
    $ec = New-Object Security.Cryptography.ECDsaCng($key)
    try { return $ec.VerifyHash($hash, $raw) } finally { $ec.Dispose(); $key.Dispose() }
}

# Select-Release picks the release Version names from GitHub's list of
# releases: its X.Y.Z decides (0.4.0 finds v0.4.0-beta), and a whole tag picks
# between two with the same X.Y.Z. CI tests it (test-install-ps1.ps1).
function Select-Release([object[]] $Releases, [string] $Version) {
    if ($Version -notmatch '^[vV]?(\d+\.\d+\.\d+)') { throw "-Version $Version isn't a version number: give it as X.Y.Z, like -Version 0.5.0. Nothing was installed." }
    $xyz = $Matches[1]
    $found = @($Releases | Where-Object { -not $_.draft -and $_.tag_name -match ('^v' + [regex]::Escape($xyz) + '(-|$)') })
    $exact = @($found | Where-Object { $_.tag_name -eq ('v' + ($Version -replace '^[vV]', '')) })
    if ($exact.Count -eq 1) { return $exact[0] }
    if ($found.Count -eq 1) { return $found[0] }
    if (-not $found) { throw "There's no release $xyz on GitHub. The releases there: $(($Releases | Where-Object { -not $_.draft } | ForEach-Object { $_.tag_name }) -join ', '). Nothing was installed." }
    throw "More than one release is $xyz ($(($found | ForEach-Object { $_.tag_name }) -join ', ')): give the whole tag, like -Version $($found[0].tag_name). Nothing was installed."
}

# Test-NewerVersion says whether version A's X.Y.Z is above B's (v0.5.0-beta
# above v0.4.0-beta). Anything without an X.Y.Z (a dev build) is never newer.
function Test-NewerVersion([string] $A, [string] $B) {
    if ($A -notmatch '^[vV]?(\d+\.\d+\.\d+)') { return $false }
    $x = [version]$Matches[1]
    if ($B -notmatch '^[vV]?(\d+\.\d+\.\d+)') { return $false }
    return $x -gt [version]$Matches[1]
}

# Read-UpdateAnswer says what an answer to the update question means: Enter is
# yes, and $null asks again. CI tests it (test-install-ps1.ps1).
function Read-UpdateAnswer([string] $Answer) {
    switch -Regex ($Answer.Trim()) {
        '^(|y|yes)$' { return 'on' }
        '^(n|no)$' { return 'off' }
    }
    return $null
}

# Test-CanAsk says whether someone's there to answer: not an RMM (SYSTEM, no
# desktop), a remote command, or PowerShell started with -NonInteractive.
function Test-CanAsk {
    if (-not [Environment]::UserInteractive -or [Security.Principal.WindowsIdentity]::GetCurrent().IsSystem) { return $false }
    if ([Environment]::GetCommandLineArgs() | Where-Object { $_ -match '^[-/]noni' }) { return $false }
    try { return -not ([Console]::IsInputRedirected -or [Console]::IsOutputRedirected) } catch { return $false }
}

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { Write-Host 'Please run PowerShell as administrator (right-click > Run as administrator) and try again.' -ForegroundColor Yellow; return }

$arch = $env:PROCESSOR_ARCHITEW6432; if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
$arch = if ($arch -eq 'ARM64') { 'arm64' } else { 'x64' }

$api = 'https://api.github.com/repos/PaulTizzone/droptrace/releases'
$headers = @{ 'User-Agent' = 'droptrace-installer' }
if ($Version) {
    Write-Host "Finding release $Version..."
    # Into a variable first: Windows PowerShell 5.1 passes a JSON array on as one object.
    $list = Invoke-RestMethod -UseBasicParsing -Uri "$($api)?per_page=100" -Headers $headers
    $rel = Select-Release -Releases $list -Version $Version
} else {
    Write-Host 'Finding the latest release...'
    $rel = Invoke-RestMethod -UseBasicParsing -Uri "$api/latest" -Headers $headers
}
# Windows won't install an older version over a newer one (the MSI refuses), so
# say so before downloading anything.
$installed = "$env:ProgramFiles\DropTrace\droptrace.exe"
if (Test-Path -LiteralPath $installed) {
    $have = ((& $installed version) -split '\s+')[1]
    if (Test-NewerVersion $have $rel.tag_name) { throw "DropTrace $have is installed, and $($rel.tag_name) is older. Windows doesn't install an older version over a newer one: uninstall DropTrace first (Settings > Apps > Installed apps; the settings and logs are kept), then run this again. Nothing was installed." }
}
# DropTrace's own MSI by its exact name: the release holds the Viewer's MSI too.
$msiName = "DropTrace-$($rel.tag_name)-$arch.msi"
$asset = $rel.assets | Where-Object { $_.name -eq $msiName } | Select-Object -First 1
$sums = $rel.assets | Where-Object { $_.name -eq 'SHA256SUMS' } | Select-Object -First 1
$sumsSig = $rel.assets | Where-Object { $_.name -eq 'SHA256SUMS.sig' } | Select-Object -First 1
if (-not $asset -or -not $sums -or -not $sumsSig) { throw "The release $($rel.tag_name) is missing the $arch MSI, SHA256SUMS or SHA256SUMS.sig, so it can't be checked. Nothing was installed." }

# A new install asks about update checks; one that has settings keeps them (the
# MSI writes UPDATE_CHECK only to a new config).
$settingKeys = @($Settings.Keys | ForEach-Object { ([string]$_).ToUpper().Trim() })
if ($settingKeys -notcontains 'UPDATE_CHECK' -and $settingKeys -notcontains 'CONFIG_FILE' -and -not (Test-Path -LiteralPath "$env:ProgramData\DropTrace\profiles") -and (Test-CanAsk)) {
    Write-Host "`nIt asks GitHub for the latest release every six hours. Nothing is installed without you."
    for ($i = 0; $i -lt 3; $i++) {
        $answer = Read-UpdateAnswer (Read-Host 'Check for updates and warn about security fixes? [Y/n]')
        if ($answer) { $Settings = $Settings.Clone(); $Settings['UPDATE_CHECK'] = $answer; break }
    }
}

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
    Invoke-WebRequest -UseBasicParsing -Uri $sumsSig.browser_download_url -OutFile (Join-Path $work 'SHA256SUMS.sig')
    $sumsBytes = [IO.File]::ReadAllBytes((Join-Path $work 'SHA256SUMS'))
    $sigBytes = [IO.File]::ReadAllBytes((Join-Path $work 'SHA256SUMS.sig'))
    if (-not (Test-SumsSignature -Sums $sumsBytes -Signature $sigBytes -KeyPem $ReleaseKey)) { throw "$($rel.tag_name)'s checksums (SHA256SUMS) aren't signed with DropTrace's release key. Nothing was installed. Please report this: https://github.com/PaulTizzone/droptrace/security" }
    Write-Host 'Release signature OK.'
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
            $wvUrl = 'https://go.microsoft.com/fwlink/p/?LinkId=2124703'
            $wv = Join-Path $work 'MicrosoftEdgeWebview2Setup.exe'
            Write-Host "  Source: Microsoft's Evergreen bootstrapper, $wvUrl"
            Invoke-WebRequest -UseBasicParsing -Uri $wvUrl -OutFile $wv
            $wvVer = (Get-Item -LiteralPath $wv).VersionInfo.FileVersion
            $wvSig = Get-AuthenticodeSignature -LiteralPath $wv
            Write-Host "  Bootstrapper version: $(if ($wvVer) { $wvVer } else { 'not stated' })"
            Write-Host "  Signature: $($wvSig.Status)$(if ($wvSig.SignerCertificate) { ', ' + $wvSig.SignerCertificate.Subject })"
            if (-not (Test-MicrosoftSigned $wv)) {
                Write-Warning 'The WebView2 installer is not signed by Microsoft, so it was not run. DropTrace works without it; only the dashboard window needs it.'
            } else {
                $wvArgs = @('/silent', '/install')
                Write-Host "  Running: MicrosoftEdgeWebview2Setup.exe $($wvArgs -join ' ')"
                $wp = Start-Process -FilePath $wv -ArgumentList $wvArgs -Wait -PassThru
                if ($wp.ExitCode -ne 0) { Write-Warning "The WebView2 installer returned $($wp.ExitCode). DropTrace works without it; only the dashboard window needs it." }
                else { Write-Host '  Result: installed (exit code 0).' }
            }
        } else {
            Write-Host "Microsoft Edge WebView2 Runtime $pv is already installed."
        }
    }

    $msiArgs = @('/i', "`"$msi`"", '/passive', '/norestart', "TRAY=$(if ($NoTray) { '0' } else { '1' })")
    # Secrets (WEB_PASSWORD, WEB_PASSWORD_HASH, an alert channel's URL,
    # token or password) never go on msiexec's command line, which EDR tools
    # and process auditing record, or on the console: they're piped to
    # `droptrace set --stdin` after the install instead, with the alert
    # channels' other settings (the MSI doesn't take ALERT_n_).
    $secrets = @()
    foreach ($k in $Settings.Keys) {
        $key = ([string]$k).ToUpper().Trim(); $val = [string]$Settings[$k]
        if ($val.Contains('"')) { throw "The value of $key contains a double quote (`"), which settings can't hold." }
        if ((@('WEB_PASSWORD', 'WEB_PASSWORD_HASH') -contains $key) -or $key -match '^ALERT_[1-5]_') { $secrets += "$key=$val"; continue }
        $msiArgs += "$key=`"$val`""
    }
    Write-Host "Installing DropTrace $($rel.tag_name)..."
    Write-Host "  Running: msiexec.exe $($msiArgs -join ' ')"
    if ($secrets) { Write-Host "  Then: droptrace set --stdin, for $(($secrets | ForEach-Object { ($_ -split '=', 2)[0] }) -join ', ') (values not shown)" }
    $p = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $msiArgs -Wait -PassThru
    if ($p.ExitCode -notin 0, 3010) { throw "The installer failed (msiexec exit code $($p.ExitCode))." }
    Write-Host "  Result: installed (exit code $($p.ExitCode)$(if ($p.ExitCode -eq 3010) { ', a restart finishes it' }))."
    $exe = "$env:ProgramFiles\DropTrace\droptrace.exe"
    if ($secrets) {
        $OutputEncoding = New-Object System.Text.UTF8Encoding($false)
        ($secrets -join "`n") | & $exe set --stdin
        if ($LASTEXITCODE) { Write-Warning 'Saving the alert channels / WEB_PASSWORD failed; set them with: droptrace set --stdin' }
    }
    Write-Host ''
    # The service writes its first status a few seconds after it starts:
    # wait for it (up to 20 s), so a fresh install doesn't report "not recording".
    for ($i = 0; $i -lt 20; $i++) {
        & $exe status *> $null
        if ($LASTEXITCODE -eq 0) { break }
        Start-Sleep -Seconds 1
    }
    & $exe status
    Write-Host "`nInstalled. Open 'DropTrace' from the Start menu for the dashboard." -ForegroundColor Green
} finally {
    Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}
