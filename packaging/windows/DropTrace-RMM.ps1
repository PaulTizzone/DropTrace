# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
<#
.SYNOPSIS
  droptrace: one script for RMM tools (NinjaOne, and any RMM that
  runs PowerShell as SYSTEM). Copy and paste the whole file as one script.

.DESCRIPTION
  Pick what it does with -Action, or in NinjaOne with a script variable called
  "Action" (a drop-down works well). Every option can be a parameter or a
  NinjaOne script variable of the same name.

  Actions
    Install      Download the MSI of the release this script came from, for this
                 machine (x64 or ARM64), check it against the SHA-256 written into
                 this script, install the WebView2 Runtime if the tray app will
                 need it, and install. Settings apply to a new config only (use
                 SetConfig to change an existing one).
    Upgrade      Same as Install; the MSI upgrades in place and keeps the config.
                 To move to a newer version, paste in that release's copy of this
                 script.
    Repair       Reinstall the same version (fixes missing files or service).
    Uninstall    Remove it. -Purge also deletes the config and logs.
    Status       Service state, the connection right now, today's dropouts.
                 Optionally writes a one-line summary to a NinjaOne custom field.
    HealthCheck  Like Status, but exits 1 on anything wrong: service not running,
                 not recording, clock not synced, settings problems, low disk.
    Start | Stop | Restart
                 Control the service.
    DumpLogs     Save the last -Days days (default 7) as a ZIP (PDF report, logs,
                 data) to -OutputPath (default C:\ProgramData\DropTrace\exports).
    SetConfig    Change settings: -Settings "KEY=value; KEY=value". Only those lines
                 of the config change; the service restarts.
    GetConfig    Show every setting and where it came from.
    TestWebhook  Send a test alert to WEBHOOK_URL.
    Version      Show the installed version and the latest release.

  Pinned downloads: each release's copy of this script carries the version and
  the SHA-256 of its MSIs (see "Pinned release" below), so it installs exactly
  those files. A changed file on GitHub, even one with a matching SHA256SUMS,
  is refused. -ReleaseTag for another version, or a copy without a pinned
  release (straight from the repository), downloads only with -AllowUnpinned,
  and then checks the release's own SHA256SUMS. -MsiSource installs your own
  copy of an MSI as it is.

  Exit codes: 0 = OK, 1 = a problem was found (useful as an alert condition),
  2 = the action failed or DropTrace isn't installed.

.EXAMPLE
  .\DropTrace-RMM.ps1 -Action Install -Settings "WEBHOOK_URL=https://ntfy.sh/acme-dropouts; KEEP_DAYS=180" -NoTray
.EXAMPLE
  .\DropTrace-RMM.ps1 -Action DumpLogs -Days 30 -OutputPath C:\Temp
.LINK
  https://github.com/PaulTizzone/droptrace
#>
[CmdletBinding()]
param(
    [ValidateSet('Install', 'Upgrade', 'Repair', 'Uninstall', 'Status', 'HealthCheck', 'Start', 'Stop', 'Restart',
        'DumpLogs', 'SetConfig', 'GetConfig', 'TestWebhook', 'Version', '')]
    [string] $Action = '',
    [string] $Settings = '',        # "KEY=value; KEY=value" (Install, Upgrade, SetConfig)
    [int]    $Days = 0,              # DumpLogs (default 7)
    [string] $OutputPath = '',       # DumpLogs
    [switch] $Purge,                 # Uninstall: also delete config and logs
    [switch] $NoTray,                # Install: no tray icon at sign-in (servers)
    [string] $ServiceAccount = '',   # Install: LocalService (default) or LocalSystem
    [string] $NinjaField = '',       # Status/HealthCheck: NinjaOne text custom field to fill
    [string] $MsiSource = '',        # Install: a local or UNC path to an MSI instead of downloading
    [string] $ReleaseTag = '',       # Install: another release, e.g. v1.0.1 (needs -AllowUnpinned)
    [switch] $AllowUnpinned          # Install: allow a download this script has no SHA-256 for
)

# ===== Optional defaults =====================================================
# Fill these in to make a ready-to-run copy for your RMM, instead of passing
# parameters each time. Parameters and NinjaOne script variables win.
$DefaultAction   = 'Status'
$DefaultSettings = ''          # e.g. 'WEBHOOK_URL=https://ntfy.sh/your-topic; KEEP_DAYS=180'
# =============================================================================

# ===== Pinned release (written by the release build; leave as it is) =========
$PinnedTag = ''
$PinnedMsi = @{
}
# =============================================================================

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'   # Invoke-WebRequest is much faster without the progress bar
$Repo = 'PaulTizzone/droptrace'

# ---- NinjaOne script variables arrive as environment variables ----
function Get-Opt([string] $name, $current) {
    if ($current -is [switch]) { if ($current.IsPresent) { return $true } }
    elseif ($current -ne '' -and $current -ne 0 -and $null -ne $current) { return $current }
    foreach ($n in @($name, $name.ToLower(), ($name.Substring(0, 1).ToLower() + $name.Substring(1)))) {
        $v = [Environment]::GetEnvironmentVariable($n)
        if ($v) { return $v }
    }
    return $current
}
# The action is checked before it's assigned: $Action keeps its ValidateSet,
# so a bad value from a NinjaOne variable would otherwise throw instead of
# failing cleanly with exit code 2.
$Actions = @('Install', 'Upgrade', 'Repair', 'Uninstall', 'Status', 'HealthCheck', 'Start', 'Stop', 'Restart',
    'DumpLogs', 'SetConfig', 'GetConfig', 'TestWebhook', 'Version')
$wantAction = [string](Get-Opt 'Action' $Action)
if (-not $wantAction) { $wantAction = $DefaultAction }
if ($Actions -notcontains $wantAction) {
    Write-Output "ERROR: unknown action '$wantAction'. Use one of: $($Actions -join ', ')"
    exit 2
}
$Action = $wantAction
$Settings = Get-Opt 'Settings' $Settings
if (-not $Settings) { $Settings = $DefaultSettings }
$Days = [int](Get-Opt 'Days' $Days); if ($Days -lt 1) { $Days = 7 }
$OutputPath = Get-Opt 'OutputPath' $OutputPath
$PurgeOn = [bool](@($true, 'true', '1', 'yes') -contains (Get-Opt 'Purge' $Purge))
$NoTrayOn = [bool](@($true, 'true', '1', 'yes') -contains (Get-Opt 'NoTray' $NoTray))
$ServiceAccount = Get-Opt 'ServiceAccount' $ServiceAccount
$NinjaField = Get-Opt 'NinjaField' $NinjaField
$MsiSource = Get-Opt 'MsiSource' $MsiSource
$ReleaseTag = Get-Opt 'ReleaseTag' $ReleaseTag
$AllowUnpinnedOn = [bool](@($true, 'true', '1', 'yes') -contains (Get-Opt 'AllowUnpinned' $AllowUnpinned))

# ---- Run as 64-bit PowerShell, even when the RMM agent is 32-bit ----
if ([Environment]::Is64BitOperatingSystem -and -not [Environment]::Is64BitProcess) {
    $ps = Join-Path $env:SystemRoot 'Sysnative\WindowsPowerShell\v1.0\powershell.exe'
    $argList = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $PSCommandPath, '-Action', $Action)
    # Settings go through the environment, not the command line: they can hold
    # secrets, and command lines are recorded by EDR tools and process auditing.
    if ($Settings) { [Environment]::SetEnvironmentVariable('Settings', $Settings, 'Process') }
    $argList += @('-Days', $Days)
    if ($OutputPath) { $argList += @('-OutputPath', $OutputPath) }
    if ($PurgeOn) { $argList += '-Purge' }
    if ($NoTrayOn) { $argList += '-NoTray' }
    if ($ServiceAccount) { $argList += @('-ServiceAccount', $ServiceAccount) }
    if ($NinjaField) { $argList += @('-NinjaField', $NinjaField) }
    if ($MsiSource) { $argList += @('-MsiSource', $MsiSource) }
    if ($ReleaseTag) { $argList += @('-ReleaseTag', $ReleaseTag) }
    if ($AllowUnpinnedOn) { $argList += '-AllowUnpinned' }
    & $ps @argList
    exit $LASTEXITCODE
}

[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$ProgramDir = Join-Path $env:ProgramFiles 'DropTrace'
$Exe = Join-Path $ProgramDir 'droptrace.exe'
$DataDir = Join-Path $env:ProgramData 'DropTrace'

function Say([string] $text) { Write-Output $text }
function Fail([string] $text, [int] $code = 2) { Write-Output "ERROR: $text"; exit $code }
function Test-Installed { Test-Path -LiteralPath $Exe }

function Get-Arch {
    $a = $env:PROCESSOR_ARCHITEW6432; if (-not $a) { $a = $env:PROCESSOR_ARCHITECTURE }
    if ($a -eq 'ARM64') { 'arm64' } else { 'x64' }
}

function Split-Settings([string] $s) {
    # "KEY=value; KEY=value" (or one per line). Values may contain commas.
    $out = [ordered]@{}
    foreach ($part in ($s -split "[;\r\n]+")) {
        $part = $part.Trim()
        if (-not $part) { continue }
        $i = $part.IndexOf('=')
        if ($i -lt 1) { Fail "'$part' in Settings isn't KEY=value" }
        $key = $part.Substring(0, $i).Trim().ToUpper()
        $val = $part.Substring($i + 1).Trim()
        if ($val.Length -ge 2 -and $val.StartsWith('"') -and $val.EndsWith('"')) { $val = $val.Substring(1, $val.Length - 2) }
        if ($val.Contains('"')) { Fail "the value of $key in Settings contains a double quote (`"), which settings can't hold" }
        $out[$key] = $val
    }
    $out
}

# Secrets (WEBHOOK_URL, WEB_PASSWORD) never go on a command line, which EDR
# tools and process auditing record: they're piped to `droptrace set --stdin`.
$SecretKeys = @('WEBHOOK_URL', 'WEB_PASSWORD')
# It prints droptrace's own output and leaves $script:SecretsSaved false on failure.
function Set-Secrets($kv) {
    $script:SecretsSaved = $true
    $lines = @($kv.GetEnumerator() | Where-Object { $SecretKeys -contains $_.Key } | ForEach-Object { "$($_.Key)=$($_.Value)" })
    if ($lines.Count -eq 0) { return }
    $OutputEncoding = New-Object System.Text.UTF8Encoding($false)
    ($lines -join "`n") | & $Exe set --stdin
    if ($LASTEXITCODE -ne 0) { $script:SecretsSaved = $false }
}

function Get-Release([string] $tag) {
    $url = if ($tag) { "https://api.github.com/repos/$Repo/releases/tags/$tag" } else { "https://api.github.com/repos/$Repo/releases/latest" }
    Invoke-RestMethod -UseBasicParsing -Uri $url -Headers @{ 'User-Agent' = 'droptrace-rmm' }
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

# The installed version's tag, e.g. v1.0.0 ('droptrace version' prints
# "droptrace v1.0.0 cli windows/amd64").
function Get-InstalledVersion {
    $out = [string](& $Exe version)
    if ($out -match '(v\d+\.\d+\.\d+\S*)') { return $Matches[1] }
    return ($out -replace '^droptrace\s+', '').Trim()
}

function Install-WebView2IfNeeded {
    $keys = @('HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}',
              'HKLM:\SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}')
    foreach ($k in $keys) {
        $pv = (Get-ItemProperty -Path $k -Name pv -ErrorAction SilentlyContinue).pv
        if ($pv -and $pv -ne '0.0.0.0') { Say "WebView2 Runtime $pv is already installed."; return }
    }
    Say 'Installing the Microsoft Edge WebView2 Runtime (the tray app''s window needs it)...'
    $dir = Join-Path $env:TEMP ("droptrace-webview2-" + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $dir | Out-Null
    Lock-Folder $dir
    $setup = Join-Path $dir 'MicrosoftEdgeWebview2Setup.exe'
    try {
        Invoke-WebRequest -UseBasicParsing -Uri 'https://go.microsoft.com/fwlink/p/?LinkId=2124703' -OutFile $setup
        if (-not (Test-MicrosoftSigned $setup)) {
            Say 'WARNING: the WebView2 installer is not signed by Microsoft, so it was not run. The service works without it; only the dashboard window needs it.'
            return
        }
        $p = Start-Process -FilePath $setup -ArgumentList '/silent', '/install' -Wait -PassThru
    } finally {
        Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
    }
    if ($p.ExitCode -ne 0) { Say "WARNING: the WebView2 installer returned $($p.ExitCode). The service works without it; only the dashboard window needs it." }
}

function Invoke-Msi([string[]] $msiArgs, [string] $what) {
    $log = Join-Path $env:TEMP "droptrace-msi.log"
    $p = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList ($msiArgs + @('/qn', '/norestart', '/l*v', "`"$log`"")) -Wait -PassThru
    if ($p.ExitCode -eq 3010) { Say "$what finished; Windows wants a restart to finish replacing files." ; return }
    if ($p.ExitCode -ne 0) {
        $tail = Get-Content $log -Tail 40 -ErrorAction SilentlyContinue | Select-String -Pattern 'error|failed|droptrace' | Select-Object -Last 10
        Fail "$what failed (msiexec exit code $($p.ExitCode)). Log: $log`n$($tail -join "`n")"
    }
}

function Install-DropTrace([switch] $Repair) {
    $arch = Get-Arch
    if ($Repair -and -not $ReleaseTag -and -not $MsiSource) {
        # Repair reinstalls the version that's there, not the newest one.
        $script:ReleaseTag = Get-InstalledVersion
    }
    $work = Join-Path $env:TEMP ("droptrace-install-" + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $work | Out-Null
    Lock-Folder $work
    try {
        if ($MsiSource) {
            $msi = $MsiSource
            Say "Using $msi"
        } else {
            $tag = if ($ReleaseTag) { $ReleaseTag } else { $PinnedTag }
            $pinned = $PinnedTag -and $tag -eq $PinnedTag
            if (-not $pinned -and -not $AllowUnpinnedOn) {
                if ($PinnedTag) { Fail "this script is pinned to $PinnedTag. For $tag, use that release's copy of this script, or add -AllowUnpinned to trust its SHA256SUMS." }
                Fail 'this copy of the script isn''t pinned to a release (use the DropTrace-RMM.ps1 attached to a release), or add -AllowUnpinned (with -ReleaseTag, or for the latest release) to trust the release''s SHA256SUMS.'
            }
            $rel = Get-Release $tag
            $asset = $rel.assets | Where-Object { $_.name -like "*-$arch.msi" } | Select-Object -First 1
            $sums = $rel.assets | Where-Object { $_.name -eq 'SHA256SUMS' } | Select-Object -First 1
            if (-not $asset) { Fail "release $($rel.tag_name) has no $arch MSI" }
            $msi = Join-Path $work $asset.name
            Say "Downloading $($asset.name) ($($rel.tag_name))..."
            Invoke-WebRequest -UseBasicParsing -Uri $asset.browser_download_url -OutFile $msi
            if ($pinned) {
                $want = $PinnedMsi[$asset.name]
                $got = (Get-FileHash -Algorithm SHA256 $msi).Hash
                if (-not $want) { Fail "this script has no SHA-256 for $($asset.name)" }
                if ($want.ToUpper() -ne $got.ToUpper()) { Fail "$($asset.name) doesn't match the SHA-256 in this script (expected $want, got $got). Not installing it." }
                Say 'Checksum OK (pinned in this script).'
            } elseif ($sums) {
                $sumFile = Join-Path $work 'SHA256SUMS'
                Invoke-WebRequest -UseBasicParsing -Uri $sums.browser_download_url -OutFile $sumFile
                $want = (Get-Content $sumFile | Where-Object { $_ -match [regex]::Escape($asset.name) + '$' } | ForEach-Object { ($_ -split '\s+')[0] }) | Select-Object -First 1
                $got = (Get-FileHash -Algorithm SHA256 $msi).Hash
                if (-not $want -or $want.ToUpper() -ne $got.ToUpper()) { Fail "checksum mismatch for $($asset.name) (expected $want, got $got)" }
                Say 'Checksum OK.'
            } else { Fail 'the release has no SHA256SUMS, so the download can''t be checked' }
        }
        if (-not $NoTrayOn) { Install-WebView2IfNeeded }
        $msiArgs = @('/i', "`"$msi`"")
        if ($Repair) { $msiArgs = @('/fvamus', "`"$msi`"") }
        $msiArgs += "TRAY=$(if ($NoTrayOn) { '0' } else { '1' })"
        if ($ServiceAccount) { $msiArgs += "SERVICE_ACCOUNT=$ServiceAccount" }
        $given = Split-Settings $Settings
        foreach ($kv in $given.GetEnumerator()) {
            if ($SecretKeys -contains $kv.Key) { continue }
            $msiArgs += "$($kv.Key)=`"$($kv.Value)`""
        }
        Invoke-Msi $msiArgs $(if ($Repair) { 'Repair' } else { 'Install' })
        Set-Secrets $given
        if (-not $SecretsSaved) { Fail 'installed, but saving WEBHOOK_URL / WEB_PASSWORD failed (see above)' }
        Start-Sleep -Seconds 3
        Say ''
        & $Exe status
        if (Test-Path (Join-Path $DataDir 'profiles')) {
            if (@($given.Keys | Where-Object { $SecretKeys -notcontains $_ }).Count -gt 0) { Say "`nNote: settings passed to Install only apply to a new config (WEBHOOK_URL and WEB_PASSWORD are always saved). To change an existing one, use -Action SetConfig." }
        }
    } finally {
        Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
    }
    exit 0
}

function Set-NinjaField([string] $line) {
    if (-not $NinjaField) { return }
    $cli = Join-Path $env:ProgramData 'NinjaRMMAgent\ninjarmm-cli.exe'
    if (Get-Command Ninja-Property-Set -ErrorAction SilentlyContinue) {
        Ninja-Property-Set $NinjaField $line
        Say "NinjaOne field '$NinjaField' set to: $line"
    } elseif (Test-Path -LiteralPath $cli) {
        & $cli set $NinjaField $line | Out-Null
        Say "NinjaOne field '$NinjaField' set to: $line"
    } else {
        Say "NinjaOne field skipped: this isn't running under the NinjaOne agent."
    }
}

# Get-LiveStatus reads the status file the service keeps up to date (or $null).
function Get-LiveStatus {
    try {
        $cfg = & $Exe check 2>$null | Select-String '^Logs:\s+(.+)$' | Select-Object -First 1
        if (-not $cfg) { return $null }
        $f = Join-Path $cfg.Matches[0].Groups[1].Value.Trim() '.status.json'
        if (-not (Test-Path $f)) { return $null }
        $s = Get-Content $f -Raw | ConvertFrom-Json
        $s | Add-Member -NotePropertyName age -NotePropertyValue ([DateTimeOffset]::UtcNow.ToUnixTimeSeconds() - $s.now)
        return $s
    } catch { return $null }
}

function Get-StatusLine {
    $svc = (Get-Service -Name 'droptrace' -ErrorAction SilentlyContinue).Status
    $s = Get-LiveStatus
    if (-not $s) { return "Service $svc; no status yet" }
    if ($s.stopped -or $s.age -gt 30) { return "Service $svc; not recording" }
    $net = if ($s.internet.down) { 'internet DOWN' } else { 'internet up' }
    $ok = @($s.probes | Where-Object { $_.kind -eq 'target' -and $_.ok })
    $rtt = if ($ok.Count) { [math]::Round(($ok | Measure-Object rtt -Average).Average, 1) } else { '-' }
    "Service $svc; $net; $rtt ms; public IP $($s.public_ip); v$($s.version)"
}

# ---- the actions ----

if ($Action -notin @('Install', 'Upgrade', 'Version') -and -not (Test-Installed)) {
    Say 'DropTrace (droptrace) is not installed on this device. Use -Action Install.'
    exit 2
}

switch ($Action) {
    'Install' { Install-DropTrace }
    'Upgrade' { Install-DropTrace }
    'Repair' { Install-DropTrace -Repair }
    'Uninstall' {
        # Find the MSI's product code in Apps & features (Win32_Product is slow and
        # makes Windows re-check every installed MSI, so it isn't used).
        $prod = Get-ChildItem 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall' -ErrorAction SilentlyContinue |
            Where-Object { $_.PSChildName -match '^\{[0-9A-Fa-f-]{36}\}$' -and (Get-ItemProperty $_.PSPath).DisplayName -eq 'DropTrace' } |
            Select-Object -First 1
        if ($prod) {
            $msiArgs = @('/x', $prod.PSChildName)
            if ($PurgeOn) { $msiArgs += 'PURGE=1' }
            Invoke-Msi $msiArgs 'Uninstall'
        } else {
            # Installed without the MSI (droptrace install).
            $a = @('uninstall'); if ($PurgeOn) { $a += '--purge' }
            & $Exe @a; if ($LASTEXITCODE) { exit 2 }
        }
        Say ('Uninstalled.' + $(if ($PurgeOn) { ' The config and logs were deleted.' } else { " The config and logs are kept in $DataDir." }))
        exit 0
    }
    'Status' {
        & $Exe status
        $code = $LASTEXITCODE
        Set-NinjaField (Get-StatusLine)
        exit $code
    }
    'HealthCheck' {
        $problems = @()
        $svc = Get-Service -Name 'droptrace' -ErrorAction SilentlyContinue
        if (-not $svc -or $svc.Status -ne 'Running') { $problems += "service is $($svc.Status)" }
        & $Exe healthcheck | Out-Null
        if ($LASTEXITCODE) { $problems += 'not recording' }
        & $Exe check 2>&1 | Out-Null
        if ($LASTEXITCODE) { $problems += 'settings have problems' }
        $statusOut = & $Exe status 2>&1 | Out-String
        $live = Get-LiveStatus
        if ($live -and $live.clock -eq 0) { $problems += 'clock not synchronised' }
        if ($live -and $live.cleanup.warn) { $problems += 'low disk space' }
        Say $statusOut
        $line = if ($problems) { 'PROBLEM: ' + ($problems -join ', ') } else { 'Healthy. ' + (Get-StatusLine) }
        Say $line
        Set-NinjaField $line
        if ($problems) { exit 1 } else { exit 0 }
    }
    { $_ -in 'Start', 'Stop', 'Restart' } {
        & $Exe $Action.ToLower()
        if ($LASTEXITCODE) { exit 2 }
        exit 0
    }
    'DumpLogs' {
        if (-not $OutputPath) { $OutputPath = Join-Path $DataDir 'exports' }
        New-Item -ItemType Directory -Force -Path $OutputPath | Out-Null
        $file = Join-Path $OutputPath ("droptrace-$env:COMPUTERNAME-" + (Get-Date -Format 'yyyy-MM-dd-HHmm') + ".zip")
        & $Exe collect --days $Days --out $file
        if ($LASTEXITCODE) { exit 2 }
        Say "Saved: $file ($([math]::Round((Get-Item $file).Length / 1MB, 2)) MB)"
        exit 0
    }
    'SetConfig' {
        $kv = Split-Settings $Settings
        if ($kv.Count -eq 0) { Fail 'SetConfig needs -Settings "KEY=value; KEY=value"' }
        $plain = @($kv.GetEnumerator() | Where-Object { $SecretKeys -notcontains $_.Key } | ForEach-Object { "$($_.Key)=$($_.Value)" })
        if ($plain.Count -gt 0) {
            $a = @('set') + $plain
            & $Exe @a
            if ($LASTEXITCODE -ne 0) { exit 2 }
        }
        Set-Secrets $kv
        if (-not $SecretsSaved) { exit 2 }
        exit 0
    }
    'GetConfig' { & $Exe check; exit $(if ($LASTEXITCODE) { 1 } else { 0 }) }
    'TestWebhook' { & $Exe test-webhook; exit $(if ($LASTEXITCODE) { 2 } else { 0 }) }
    'Version' {
        $have = if (Test-Installed) { Get-InstalledVersion } else { 'not installed' }
        try { $latest = (Get-Release '').tag_name } catch { $latest = "unknown ($($_.Exception.Message))" }
        Say "Installed:   $have"
        Say "This script: $(if ($PinnedTag) { $PinnedTag } else { 'not pinned to a release' })"
        Say "Latest:      $latest"
        exit 0
    }
    default { Fail "unknown action '$Action'" }
}
