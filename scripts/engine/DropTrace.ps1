<#
.SYNOPSIS
  droptrace - log internet dropouts, with traceroutes captured as they happen.
  Engine for Windows. Works with the Windows PowerShell 5.1 built into Windows 10/11
  and Server 2016+, and with PowerShell 7.

.DESCRIPTION
  Pings one target every PING_EVERY seconds and writes two logs a day, in the
  same format as the DropTrace programs (docs/log-format.md):
    droptrace-YYYY-MM-DD.log       everything: a SUMMARY line each minute (sent,
                                   replies, lost, loss %, min/avg/max latency, jitter),
                                   every missed ping, DROPOUT / RESTORED markers, and a
                                   traceroute every TRACE_EVERY seconds plus one at
                                   each dropout and recovery
    droptrace-YYYY-MM-DD.hits.log  just the failures: each missed ping, and the
                                   traceroutes taken at dropouts and recoveries
  Old logs are compressed, and deleted by age, size and free disk space.

  Commands: run, on, off, status, check, collect, install, uninstall, cleanup, help.
  Run "droptrace help" (or this script with "help") for details.

  Project page: https://github.com/PaulTizzone/droptrace
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0)] [string] $Command = 'help',
    [string] $Mode,
    [Alias('Targets')] [string] $Target,
    [string] $PingEvery,
    [string] $PingTimeout,
    [string] $Interface,
    [string] $TraceEvery,
    [string] $TraceMaxHops,
    [string] $TraceProtocol,
    [string] $KeepDays,
    [string] $MaxLogSize,
    [string] $DiskMinFree,
    [string] $LogDir,
    [string] $LogsReadableBy,
    [int]    $Days = 7,
    [string] $Out,
    [switch] $Short,
    [switch] $Purge,
    [switch] $Viewer,
    [switch] $Yes,
    [switch] $PauseAtEnd
)

$ErrorActionPreference = 'Stop'
$DtVersion  = 'dev'   # set by the release build
$DtRepo     = 'https://github.com/PaulTizzone/droptrace'
$Inv        = [Globalization.CultureInfo]::InvariantCulture
$Utf8       = New-Object System.Text.UTF8Encoding($false)
$EngineName = 'DropTrace.ps1'
$TaskFolder = '\DropTrace\'
$SystemTask = 'droptrace'
$UserTask   = 'droptrace-user-' + $env:USERNAME
$PowerShellExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'

# --- Who we are, and where things go ---------------------------------------------------
$Identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$IsAdmin  = (New-Object Security.Principal.WindowsPrincipal($Identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
$IsSystem = $Identity.User.Value -eq 'S-1-5-18'

# The service's settings and logs go in ProgramData; its program files go in
# Program Files, which only administrators can change (SYSTEM runs them).
$SysDir = Join-Path $env:ProgramData 'DropTrace'
$SysProgDir = Join-Path $(if ($env:ProgramW6432) { $env:ProgramW6432 } else { $env:ProgramFiles }) 'DropTrace\scripts'
$UsrDir = if ($env:LOCALAPPDATA) { Join-Path $env:LOCALAPPDATA 'DropTrace' } else { $null }
$ScopeDir = if ($IsAdmin -or -not $UsrDir) { $SysDir } else { $UsrDir }

# --- Settings ------------------------------------------------------------------------
# The scripts' settings, from droptrace-scripts.conf: the same keys, defaults and
# syntax as the programs' droptrace.conf, just fewer of them.
$Defaults = [ordered]@{
    TARGETS        = '8.8.8.8 Google'
    PING_EVERY     = '1'
    PING_TIMEOUT   = '1'
    INTERFACE      = ''
    TRACE_EVERY    = '300'
    TRACE_MAX_HOPS = '20'
    TRACE_PROTOCOL = 'icmp'
    LOG_DIR        = ''
    KEEP_DAYS      = '90'
    MAX_LOG_SIZE   = '0'
    DISK_MIN_FREE  = '10%'
    LOGS_READABLE_BY = 'users'
}
$S = [ordered]@{}
foreach ($k in $Defaults.Keys) { $S[$k] = $Defaults[$k] }
$ParamMap = [ordered]@{
    Target = 'TARGETS'; PingEvery = 'PING_EVERY'; PingTimeout = 'PING_TIMEOUT'; Interface = 'INTERFACE'
    TraceEvery = 'TRACE_EVERY'; TraceMaxHops = 'TRACE_MAX_HOPS'; TraceProtocol = 'TRACE_PROTOCOL'
    LogDir = 'LOG_DIR'; KeepDays = 'KEEP_DAYS'; MaxLogSize = 'MAX_LOG_SIZE'; DiskMinFree = 'DISK_MIN_FREE'
    LogsReadableBy = 'LOGS_READABLE_BY'
}
$DropAfter = 3   # missed pings in a row before a dropout (fixed: the scripts watch one target)
$ConfName  = 'droptrace-scripts.conf'

function Fail([string] $Message) { throw (New-Object System.InvalidOperationException($Message)) }
function Say([string] $Message) { Write-Output "==> $Message" }

function Get-ConfigPath {
    if ($env:DT_CONFIG) { return $env:DT_CONFIG }
    $sys = Join-Path $SysDir $ConfName
    if ($IsAdmin -or -not $UsrDir) { return $sys }
    $usr = Join-Path $UsrDir $ConfName
    if (Test-Path -LiteralPath $usr) { return $usr }
    return $sys
}

# Read KEY=value lines. The file is parsed, never executed.
function Read-Config([string] $Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    foreach ($line in [IO.File]::ReadAllLines($Path)) {
        $m = [regex]::Match($line, '^\s*([A-Z_]+)\s*=\s*(.*?)\s*$')
        if (-not $m.Success) { continue }
        $k = $m.Groups[1].Value; $v = $m.Groups[2].Value
        if ($v.Length -ge 2 -and (($v[0] -eq '"' -and $v[-1] -eq '"') -or ($v[0] -eq "'" -and $v[-1] -eq "'"))) {
            $v = $v.Substring(1, $v.Length - 2)
        }
        if ($S.Contains($k)) { $S[$k] = $v }
    }
}

# Settings given as parameters (-Target '1.1.1.1 Cloudflare' -KeepDays 30 ...), as KEY=value pairs
function Get-GivenSettings {
    $given = [ordered]@{}
    foreach ($p in $ParamMap.Keys) {
        if ($PSBoundParameters_Copy.ContainsKey($p)) { $given[$ParamMap[$p]] = [string]$PSBoundParameters_Copy[$p] }
    }
    return $given
}

# The programs' default profile's log folder, so a program carries on the history
function Get-DefaultLogDir { Join-Path $ScopeDir 'logs\default' }

# The logs used to go straight into ...\logs; they're in logs\default now.
function Move-OldLogs([string] $To) {
    if ((Split-Path $To -Leaf) -ne 'default') { return }
    $old = Split-Path $To -Parent
    if (-not (Test-Path -LiteralPath $old)) { return }
    $files = @(Get-ChildItem -LiteralPath $old -File -Force -ErrorAction SilentlyContinue | Where-Object { $_.Name -like 'droptrace-*.log*' -or $_.Name -eq '.droptrace.pid' })
    if (-not $files.Count) { return }
    if (-not (Test-Path -LiteralPath $To)) { New-Item -ItemType Directory -Path $To -Force | Out-Null }
    foreach ($f in $files) {
        $dst = Join-Path $To $f.Name
        if (-not (Test-Path -LiteralPath $dst)) { Move-Item -LiteralPath $f.FullName -Destination $dst -ErrorAction SilentlyContinue }
    }
}

# TARGETS is written as in droptrace.conf ("8.8.8.8 Google, 1.1.1.1 Cloudflare").
# The scripts ping one target: the last one. PingName is how the logs write it,
# e.g. "1.1.1.1 (Cloudflare)".
$PingTarget = ''; $PingLabel = ''; $PingName = ''
function Set-PingTarget {
    $last = ($S.TARGETS -split ',')[-1].Trim()
    $parts = $last -split '\s+', 2
    $script:PingTarget = $parts[0].Trim('[', ']')
    # "8.8.8.8 (Google)" is written like "8.8.8.8 Google"
    $script:PingLabel = if ($parts.Count -gt 1) { $parts[1].Trim().TrimStart('(').TrimEnd(')') } else { '' }
    $script:PingName = if ($script:PingLabel) { '{0} ({1})' -f $script:PingTarget, $script:PingLabel } else { $script:PingTarget }
}

function Initialize-Settings {
    $script:ConfigPath = Get-ConfigPath
    Read-Config $script:ConfigPath
    # DT_<KEY> environment variables win over the config file, as in the programs.
    foreach ($k in @($S.Keys)) {
        $v = [Environment]::GetEnvironmentVariable('DT_' + $k)
        if ($null -ne $v) { $S[$k] = $v }
    }
    $given = Get-GivenSettings
    foreach ($k in $given.Keys) { $S[$k] = $given[$k] }
    if (-not $S.LOG_DIR) { $S.LOG_DIR = Get-DefaultLogDir }
    Set-PingTarget
}

# "10%" | "500M" | "2G" | "123456" | "0" -> @{ Pct = 10 } / @{ Bytes = 524288000 } / @{ Off = $true }, or $null
function Get-SizeSpec([string] $Value) {
    $v = ($Value -replace '\s', '').ToUpper() -replace 'I?B$', ''
    if ($v -eq '' -or $v -eq '0' -or $v -eq 'OFF') { return @{ Off = $true } }
    if ($v -match '^([0-9]+(\.[0-9]+)?)%$') { return @{ Pct = [double]::Parse($Matches[1], $Inv) } }
    if ($v -match '^([0-9]+(\.[0-9]+)?)([KMGT]?)$') {
        $mult = switch ($Matches[3]) { 'K' { 1KB } 'M' { 1MB } 'G' { 1GB } 'T' { 1TB } default { 1 } }
        return @{ Bytes = [double]::Parse($Matches[1], $Inv) * $mult }
    }
    return $null
}

function Get-Seconds([string] $Value) {
    $d = 0.0
    if ($Value -match '^[0-9]+(\.[0-9]+)?$' -and [double]::TryParse($Value, [Globalization.NumberStyles]::Float, $Inv, [ref]$d)) { return $d }
    return -1
}

function Test-Settings {
    foreach ($k in 'TRACE_EVERY', 'TRACE_MAX_HOPS') {
        if ($S[$k] -notmatch '^[1-9][0-9]*$') { Fail "$k must be a whole number above 0 (it's '$($S[$k])')" }
    }
    $every = Get-Seconds $S.PING_EVERY; $timeout = Get-Seconds $S.PING_TIMEOUT
    if ($every -lt 0.5 -or $every -gt 60) { Fail "PING_EVERY must be a number of seconds from 0.5 to 60 (it's '$($S.PING_EVERY)')" }
    if ($timeout -lt 0.1 -or $timeout -gt 60) { Fail "PING_TIMEOUT must be a number of seconds from 0.1 to 60 (it's '$($S.PING_TIMEOUT)')" }
    if ($timeout -gt $every) { Fail "PING_TIMEOUT ($($S.PING_TIMEOUT)) can't be longer than PING_EVERY ($($S.PING_EVERY))" }
    if ($S.KEEP_DAYS -notmatch '^(0|[1-9][0-9]*)$') { Fail "KEEP_DAYS must be a whole number, or 0 to keep logs forever (it's '$($S.KEEP_DAYS)')" }
    $max = Get-SizeSpec $S.MAX_LOG_SIZE
    if (-not $max -or $max.Pct) { Fail "MAX_LOG_SIZE must be a size like 500M or 2G, or 0 (it's '$($S.MAX_LOG_SIZE)')" }
    if ($S.LOGS_READABLE_BY -notmatch '^(users|admins)$') { Fail "LOGS_READABLE_BY must be users or admins (it's '$($S.LOGS_READABLE_BY)')" }
    $free = Get-SizeSpec $S.DISK_MIN_FREE
    if (-not $free) { Fail "DISK_MIN_FREE must be a % like 10%, a size like 500M or 2G, or 0 (it's '$($S.DISK_MIN_FREE)')" }
    if ($free.Pct -ge 100) { Fail 'DISK_MIN_FREE must be below 100%' }
    Set-PingTarget
    # IPv4, or (optionally) IPv6: Windows pings and traces either the same way
    $ipOk = $null
    if (-not [Net.IPAddress]::TryParse($script:PingTarget, [ref]$ipOk) -or $script:PingTarget -notmatch '^[0-9A-Fa-f:.]+$' -or $script:PingTarget -notmatch '[.:]') {
        Fail "TARGETS must be an IPv4 or IPv6 address with an optional label (it's '$($S.TARGETS)')"
    }
    if ($S.TRACE_PROTOCOL -notmatch '^(udp|icmp|tcp)$') { Fail "TRACE_PROTOCOL must be icmp, udp or tcp (it's '$($S.TRACE_PROTOCOL)')" }
    if (-not [IO.Path]::IsPathRooted($S.LOG_DIR)) { Fail "LOG_DIR must be a full path (it's '$($S.LOG_DIR)')" }
}

function Get-Notes {
    $notes = @()
    if ($S.INTERFACE) { $notes += "INTERFACE is set to '$($S.INTERFACE)', but Windows always uses the default route, so it's ignored" }
    if ($S.TRACE_PROTOCOL -ne 'icmp') { $notes += "traceroutes on Windows always use icmp" }
    return $notes
}

# --- Time and log helpers --------------------------------------------------------------
function Get-Stamp([datetime] $When = [datetime]::Now) {
    $o = [TimeZoneInfo]::Local.GetUtcOffset($When)
    $sign = if ($o -lt [TimeSpan]::Zero) { '-' } else { '+' }
    '{0} {1}{2:00}{3:00}' -f $When.ToString('yyyy-MM-dd HH:mm:ss', $Inv), $sign, [Math]::Abs($o.Hours), [Math]::Abs($o.Minutes)
}
function Get-DayName([datetime] $When, [string] $Ext = '.log') { 'droptrace-' + $When.ToString('yyyy-MM-dd', $Inv) + $Ext }

# Formats shared with the programs, so the logs match line for line (docs/log-format.md)
function Format-Num([double] $v) { $v.ToString('0.######', $Inv) }   # 2, 0.5
function Format-Dur([double] $Seconds) {   # 42s, 3m 12s, 2h 5m, 1d 4h
    $s = [long][Math]::Round($Seconds, [MidpointRounding]::AwayFromZero)
    if ($s -lt 60) { return "${s}s" }
    if ($s -lt 3600) { return '{0}m {1}s' -f [Math]::Floor($s / 60), ($s % 60) }
    if ($s -lt 86400) { return '{0}h {1}m' -f [Math]::Floor($s / 3600), [Math]::Floor(($s % 3600) / 60) }
    return '{0}d {1}h' -f [Math]::Floor($s / 86400), [Math]::Floor(($s % 86400) / 3600)
}
function Format-Ms([double] $v) {   # 12.4, or 143 from 100 up
    $v = [Math]::Round($v, 1, [MidpointRounding]::AwayFromZero)
    if ($v -ge 100) { return $v.ToString('0', $Inv) }
    return $v.ToString('0.0', $Inv)
}
function Format-Bytes([double] $b) {   # 512 B, 1.2 MB
    if ($b -lt 1024) { return '{0} B' -f [long]$b }
    $d = 1024.0; $e = 0; $n = [Math]::Floor($b / 1024)
    while ($n -ge 1024) { $n = [Math]::Floor($n / 1024); $d *= 1024; $e++ }
    return ($b / $d).ToString('0.0', $Inv) + ' ' + 'KMGTPE'[$e] + 'B'
}
function Format-Limit($Spec) {   # a Get-SizeSpec result -> 10%, 2.0 GB
    if ($Spec.Pct) { return (Format-Num $Spec.Pct) + '%' }
    if ($Spec.Bytes) { return Format-Bytes $Spec.Bytes }
    return 'off'
}

# Log files use plain LF line ends, as the programs write them.
function Add-LogText([string] $File, [string] $Text) {
    for ($i = 0; $i -lt 10; $i++) {
        try { [IO.File]::AppendAllText($File, $Text + "`n", $Utf8); break }
        catch { [Threading.Thread]::Sleep(50) }   # another process briefly has the file open
    }
}

$script:Echo = $false
# The verbose log
function Write-Log([string] $Text, [datetime] $FileDate = [datetime]::Now) {
    Add-LogText ([IO.Path]::Combine($S.LOG_DIR, (Get-DayName $FileDate))) $Text
    if ($script:Echo) { Write-Host $Text }
}
# The hits log: raw failures only
function Write-Hit([string] $Text) {
    Add-LogText ([IO.Path]::Combine($S.LOG_DIR, (Get-DayName ([datetime]::Now) '.hits.log'))) $Text
}

function Read-LogLines([string] $Path) {
    $fs = New-Object IO.FileStream($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite)
    $stream = $fs
    if ($Path -like '*.gz') { $stream = New-Object IO.Compression.GZipStream($fs, [IO.Compression.CompressionMode]::Decompress) }
    $reader = New-Object IO.StreamReader($stream)
    try { return ($reader.ReadToEnd() -split "`r?`n") } finally { $reader.Dispose(); $fs.Dispose() }
}

function Get-PidFile([string] $Dir) { Join-Path $Dir '.droptrace.pid' }
# 'droptrace off' asks the logger to stop by leaving this file; it checks every ping
function Get-StopFile([string] $Dir) { Join-Path $Dir '.droptrace.stop' }

# Where a scope's program files are (the engine and the droptrace command)
function Get-ProgDir([string] $Scope) { if ($Scope -eq 'System') { $SysProgDir } else { $UsrDir } }
# A scope's settings folder
function Get-DataDir([string] $Scope) { if ($Scope -eq 'System') { $SysDir } else { $UsrDir } }

# A scope's log folder: LOG_DIR from its config, or the default
function Get-ScopeLogDir([string] $Scope) {
    $dir = Get-DataDir $Scope
    $conf = Join-Path $dir $ConfName
    if (Test-Path -LiteralPath $conf) {
        foreach ($line in [IO.File]::ReadAllLines($conf)) {
            $m = [regex]::Match($line, '^\s*LOG_DIR\s*=\s*"?(.*?)"?\s*$')
            if ($m.Success -and $m.Groups[1].Value) { return $m.Groups[1].Value }
        }
    }
    return (Join-Path $dir 'logs\default')
}

# NT SERVICE\droptrace, the programs' service's own SID (cmd/droptrace/servicesid.go
# works it out; its test keeps this copy the same). Named here so a program
# installed later can carry on these logs.
$SvcSid = 'S-1-5-80-3981340027-2730859088-609921469-1367576150-2363988371'

# Lock down the service's ProgramData folder the same way as the programs do:
# owned by Administrators; SYSTEM and Administrators can change everything,
# the programs' service (by its own SID) can read the settings and change the
# logs, and everyone else can only read (nobody else at all with
# LOGS_READABLE_BY=admins). Run on every install, whether or not the folder
# was already there. Links and junctions are never followed: one planted in
# the folder could otherwise point SYSTEM at any file on the machine.
function Protect-DataDir([bool] $AdminsOnly) {
    if ((Get-Item -LiteralPath $SysDir -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        Fail "$SysDir is a link or junction, not a folder. Delete it and install again."
    }
    # A folder someone else made first belongs to them: take it (and anything
    # in it that isn't owned by Administrators or SYSTEM) for Administrators.
    $takeown = Join-Path $env:SystemRoot 'System32\takeown.exe'
    $ours = 'S-1-5-32-544', 'S-1-5-18'
    foreach ($item in @(Get-Item -LiteralPath $SysDir -Force) + @(Get-OwnItems $SysDir)) {
        $owner = try { (Get-Acl -LiteralPath $item.FullName).GetOwner([Security.Principal.SecurityIdentifier]).Value } catch { '' }
        if ($ours -notcontains $owner) { & $takeown /F $item.FullName /A 2>$null | Out-Null }
    }
    Set-DataDirAcl $AdminsOnly
}

# Every file and folder under $Dir, never going into a link or junction (and
# leaving them out).
function Get-OwnItems([string] $Dir) {
    $out = New-Object System.Collections.Generic.List[IO.FileSystemInfo]
    $todo = New-Object System.Collections.Generic.Stack[string]
    $todo.Push($Dir)
    while ($todo.Count -gt 0) {
        $items = try { ([IO.DirectoryInfo]$todo.Pop()).GetFileSystemInfos() } catch { @() }   # unreadable: nothing to fix there
        foreach ($i in $items) {
            if ($i.Attributes -band [IO.FileAttributes]::ReparsePoint) { continue }
            $out.Add($i)
            if ($i -is [IO.DirectoryInfo]) { $todo.Push($i.FullName) }
        }
    }
    return , $out
}

# Give everything under $Dir its folder's permissions (dropping its own), as
# icacls /reset /T does, but without following links or junctions.
function Reset-ItemAcls([string] $Dir) {
    foreach ($i in (Get-OwnItems $Dir)) {
        try {
            if ($i -is [IO.DirectoryInfo]) { $sec = New-Object System.Security.AccessControl.DirectorySecurity }
            else { $sec = New-Object System.Security.AccessControl.FileSecurity }
            # An empty list of its own (never "no list", which would let anyone in),
            # taking the folder's: Windows adds the inherited entries when it's set.
            $sec.SetSecurityDescriptorSddlForm('D:')
            $sec.SetAccessRuleProtection($false, $false)
            if ($i -is [IO.DirectoryInfo]) { [IO.Directory]::SetAccessControl($i.FullName, $sec) }
            else { [IO.File]::SetAccessControl($i.FullName, $sec) }
        } catch { $null = $_ }   # a file the logger has open right now: it's set again at the next start
    }
}

# The data folder's and its logs folder's permissions (the programs' SDDLs).
# Users can read them unless AdminsOnly.
function Get-DirSddl([bool] $Logs, [bool] $AdminsOnly) {
    $sddl = 'O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)' + $(if ($Logs) { "(A;OICI;0x1301bf;;;$SvcSid)" } else { "(A;OICI;0x1200a9;;;$SvcSid)" })
    if (-not $AdminsOnly) { $sddl += '(A;OICI;0x1200a9;;;BU)' }
    return $sddl
}
function Set-DataDirAcl([bool] $AdminsOnly) {
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetSecurityDescriptorSddlForm((Get-DirSddl $false $AdminsOnly))
    Set-Acl -LiteralPath $SysDir -AclObject $acl
    # Anything already there takes the folder's permissions (and loses its own)
    Reset-ItemAcls $SysDir
    $logs = Join-Path $SysDir 'logs'
    if (-not (Test-Path -LiteralPath $logs)) { New-Item -ItemType Directory -Path $logs | Out-Null }
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetSecurityDescriptorSddlForm((Get-DirSddl $true $AdminsOnly))
    Set-Acl -LiteralPath $logs -AclObject $acl
    Reset-ItemAcls $logs
    if (Test-Path -LiteralPath (Join-Path $SysDir 'exports')) { Protect-ExportsDir }
}

# The folder collect saves administrators' log ZIPs in: SYSTEM and
# Administrators only, whatever LOGS_READABLE_BY says.
function Protect-ExportsDir {
    $dir = Join-Path $SysDir 'exports'
    if (-not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Path $dir | Out-Null }
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetSecurityDescriptorSddlForm('O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)')
    Set-Acl -LiteralPath $dir -AclObject $acl
    Reset-ItemAcls $dir
}

# A LOG_DIR of your own gets the same protected permissions as the standard
# one, so nobody but administrators can plant files or links in it for the
# SYSTEM task to follow. It must be a folder for DropTrace alone.
function Protect-CustomLogDir([string] $Dir, [bool] $AdminsOnly) {
    $std = (Join-Path $SysDir 'logs').TrimEnd('\') + '\'
    $full = [IO.Path]::GetFullPath($Dir).TrimEnd('\') + '\'
    if ($full.StartsWith($std, [StringComparison]::OrdinalIgnoreCase)) { return }
    if (-not (Test-Path -LiteralPath $Dir)) { New-Item -ItemType Directory -Path $Dir -Force | Out-Null }
    $foreign = @(Get-ChildItem -LiteralPath $Dir -Force | Where-Object {
        $_.PSIsContainer -or ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $_.Name -notmatch '^(droptrace-.+|\.droptrace\.(pid|stop))$' })
    if ($foreign.Count -gt 0) {
        Fail "LOG_DIR $Dir holds $($foreign[0].Name), which isn't droptrace's. Use an empty folder (or one for droptrace alone): its permissions are set so only administrators and the logger can change it."
    }
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetSecurityDescriptorSddlForm((Get-DirSddl $true $AdminsOnly))
    Set-Acl -LiteralPath $Dir -AclObject $acl
    Reset-ItemAcls $Dir
}

# LOGS_READABLE_BY as it will be after an install: given, else the config's
function Test-AdminsOnly([string] $Conf, $Given) {
    if ($Given.Contains('LOGS_READABLE_BY')) { return $Given['LOGS_READABLE_BY'] -eq 'admins' }
    if (Test-Path -LiteralPath $Conf) {
        foreach ($line in [IO.File]::ReadAllLines($Conf)) {
            if ($line -match '^\s*LOGS_READABLE_BY\s*=\s*"?admins"?\s*$') { return $true }
        }
    }
    return $false
}

# One argument for a Windows command line, quoted so it arrives exactly as given
function ConvertTo-CmdArg([string] $Value) {
    if ($Value -ne '' -and $Value -notmatch '[\s"]') { return $Value }
    $v = [regex]::Replace($Value, '(\\*)"', '$1$1\"')
    $v = [regex]::Replace($v, '(\\+)$', '$1$1')
    return '"' + $v + '"'
}
function Get-RunningPid([string] $Dir) {
    $f = Get-PidFile $Dir
    if (-not (Test-Path -LiteralPath $f)) { return $null }
    $id = 0
    if (-not [int]::TryParse(([IO.File]::ReadAllText($f)).Trim(), [ref]$id)) { return $null }
    $p = Get-Process -Id $id -ErrorAction SilentlyContinue
    if ($p -and $p.ProcessName -match '^(powershell|pwsh)$') { return $id }
    return $null
}

# A normal user with no logs of their own is shown the system logs, which the service writes
function Get-ReadLogDir {
    if (-not $IsAdmin -and -not (Test-Path -LiteralPath $S.LOG_DIR)) {
        $sysLogs = Join-Path $SysDir 'logs\default'
        if (Test-Path -LiteralPath $sysLogs) { return $sysLogs }
    }
    return $S.LOG_DIR
}

# --- Log cleanup ------------------------------------------------------------------------------
# Past days are compressed. Then, oldest days first and never today:
#   KEEP_DAYS      days older than this are deleted
#   MAX_LOG_SIZE   days are deleted while the logs use more than this
#   DISK_MIN_FREE  days are deleted while the disk has less free space than this
# Only regular files: never a link, junction or other reparse point, which
# compressing or deleting would otherwise follow.
function Get-LogFiles([string] $Dir, [string] $Filter = '*') {
    Get-ChildItem -LiteralPath $Dir -File -Filter $Filter | Where-Object { -not ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) }
}

function Compress-LogFile([string] $Path) {
    if ((Get-Item -LiteralPath $Path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { return }
    $dest = $Path + '.gz'
    $n = 1
    while (Test-Path -LiteralPath $dest) { $dest = $Path -replace '\.log$', ".$n.log.gz"; $n++ }
    $in = New-Object IO.FileStream($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite)
    # CreateNew: a fresh file, never one already there (it could be a link).
    try { $outFile = New-Object IO.FileStream($dest, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write) } catch { $in.Dispose(); throw }
    $gz = New-Object IO.Compression.GZipStream($outFile, [IO.Compression.CompressionMode]::Compress)
    try { $in.CopyTo($gz) } finally { $gz.Dispose(); $outFile.Dispose(); $in.Dispose() }
    Remove-Item -LiteralPath $Path -Force
}

function Test-LowSpace($Spec, [string] $Dir) {
    if ($Spec.Off) { return $false }
    try { $drive = New-Object IO.DriveInfo([IO.Path]::GetPathRoot((Resolve-Path -LiteralPath $Dir).Path)) } catch { return $false }
    if (-not $drive.TotalSize) { return $false }
    if ($Spec.Pct) { return ($drive.AvailableFreeSpace * 100.0 / $drive.TotalSize) -lt $Spec.Pct }
    return $drive.AvailableFreeSpace -lt $Spec.Bytes
}

function Invoke-Cleanup([string] $Dir) {
    if (-not (Test-Path -LiteralPath $Dir)) { return }
    $today = (Get-Date).ToString('yyyy-MM-dd', $Inv)
    $days = @{}
    foreach ($f in Get-LogFiles $Dir) {
        $m = [regex]::Match($f.Name, '^droptrace-(\d{4}-\d{2}-\d{2})\.')
        if (-not $m.Success) { continue }
        $day = $m.Groups[1].Value
        try {
            if ($day -ne $today -and $f.Name -like '*.log') { Compress-LogFile $f.FullName }
        } catch { $null = $_ }   # still being written, or locked: tried again next cleanup
        if (-not $days.ContainsKey($day)) { $days[$day] = 0 }
    }
    # Each day's size, oldest first
    $list = New-Object System.Collections.ArrayList
    $total = 0
    foreach ($day in ($days.Keys | Sort-Object)) {
        $size = 0
        foreach ($f in Get-LogFiles $Dir "droptrace-$day.*") { $size += $f.Length }
        [void]$list.Add(@{ Day = $day; Size = $size }); $total += $size
    }
    $log = ($Dir -eq $S.LOG_DIR)
    $remove = {
        param($d, $why)
        Get-LogFiles $Dir "droptrace-$($d.Day).*" | Remove-Item -Force -ErrorAction SilentlyContinue
        $script:CleanupTotal -= $d.Size
        if ($log) { Write-Log ("[{0}] CLEANUP deleted {1} ({2}): {3}" -f (Get-Stamp), $d.Day, (Format-Bytes $d.Size), $why) }
    }
    $script:CleanupTotal = $total
    if ($S.KEEP_DAYS -ne '0') {
        $cutoff = (Get-Date).AddDays( - [int]$S.KEEP_DAYS).ToString('yyyy-MM-dd', $Inv)
        foreach ($d in @($list)) {
            if ($d.Day -lt $cutoff -and $d.Day -lt $today) {
                & $remove $d "older than KEEP_DAYS ($($S.KEEP_DAYS) days)"; $list.Remove($d)
            }
        }
    }
    $max = Get-SizeSpec $S.MAX_LOG_SIZE
    if ($max -and $max.Bytes) {
        while ($list.Count -and $script:CleanupTotal -gt $max.Bytes -and $list[0].Day -lt $today) {
            & $remove $list[0] "logs over MAX_LOG_SIZE ($(Format-Bytes $max.Bytes))"; $list.RemoveAt(0)
        }
    }
    $free = Get-SizeSpec $S.DISK_MIN_FREE
    if ($free) {
        while ($list.Count -and $list[0].Day -lt $today -and (Test-LowSpace $free $Dir)) {
            & $remove $list[0] "disk free space below DISK_MIN_FREE ($(Format-Limit $free))"; $list.RemoveAt(0)
        }
    }
}

# --- Traceroute (runs in the background, one probe per hop) ---------------------------------
# Each hop comes back as "ttl|address|ms|kind" (kind: hop, reached, unreachable or none),
# and is written as the programs write theirs.
$TraceScript = {
    param($Target, $MaxHops)
    $inv = [Globalization.CultureInfo]::InvariantCulture
    $hops = New-Object System.Collections.Generic.List[string]
    $pinger = New-Object System.Net.NetworkInformation.Ping
    $buffer = New-Object byte[] 32
    for ($ttl = 1; $ttl -le $MaxHops; $ttl++) {
        $options = New-Object System.Net.NetworkInformation.PingOptions($ttl, $true)
        $watch = [Diagnostics.Stopwatch]::StartNew()
        try { $reply = $pinger.Send($Target, 1000, $buffer, $options) } catch { break }
        $ms = $watch.Elapsed.TotalMilliseconds
        $status = [string]$reply.Status
        $addr = if ($reply.Address) { [string]$reply.Address } else { '' }
        if ($status -eq 'Success') { $hops.Add([string]::Format($inv, '{0}|{1}|{2}|reached', $ttl, $addr, $ms)); break }
        elseif ($status -eq 'TtlExpired') { $hops.Add([string]::Format($inv, '{0}|{1}|{2}|hop', $ttl, $addr, $ms)) }
        elseif ($status -like 'Destination*Unreachable' -and $addr -and $addr -ne '0.0.0.0') {
            $hops.Add([string]::Format($inv, '{0}|{1}|{2}|unreachable', $ttl, $addr, $ms)); break
        }
        else { $hops.Add(('{0}||0|none' -f $ttl)) }
    }
    $pinger.Dispose()
    $hops
}

# The TRACEROUTE entry for a finished trace
function Format-Trace([string] $Why, [string[]] $Hops) {
    $body = ''; $last = ''; $reached = $false
    foreach ($h in $Hops) {
        $f = $h -split '\|'
        if ($f.Count -lt 4) { continue }
        $ttl = [int]$f[0]
        if ($f[3] -eq 'none') { $body += "`n" + ('    {0,2}  *' -f $ttl); continue }
        $extra = if ($f[3] -eq 'unreachable') { '  !unreachable' } else { '' }
        $body += "`n" + ('    {0,2}  {1,-15}  {2} ms{3}' -f $ttl, $f[1], (Format-Ms ([double]::Parse($f[2], $Inv))), $extra)
        $last = "hop $ttl ($($f[1]))"
        $reached = ($f[3] -eq 'reached')
    }
    $summary = if ($reached) { 'reached the target' } elseif ($last) { "stopped after $last" } else { 'no hop answered' }
    return ('TRACEROUTE ({0}) to {1}, {2} hops max: {3}{4}' -f $Why, $script:PingTarget, $S.TRACE_MAX_HOPS, $summary, $body)
}

$script:Traces = New-Object System.Collections.ArrayList
# Write-Traceroute <startup|scheduled|dropout|restored>: a traceroute into the log; dropout
# and restored ones go in the hits log too.
function Write-Traceroute([string] $Why) {
    if ($script:Traces.Count -ge 5) { return }   # never pile up
    $ps = [PowerShell]::Create()
    [void]$ps.AddScript($TraceScript.ToString()).AddArgument($script:PingTarget).AddArgument([int]$S.TRACE_MAX_HOPS)
    $item = New-Object PSObject -Property @{ PS = $ps; Handle = $ps.BeginInvoke(); Why = $Why; Start = (Get-Stamp) }
    [void]$script:Traces.Add($item)
}
function Complete-Traces {
    foreach ($t in @($script:Traces)) {
        if (-not $t.Handle.IsCompleted) { continue }
        try { $hops = @($t.PS.EndInvoke($t.Handle) | ForEach-Object { [string]$_ }) }
        catch { $hops = @() }
        $t.PS.Dispose()
        $script:Traces.Remove($t)
        $text = '[{0}] {1}' -f $t.Start, (Format-Trace $t.Why $hops)
        Write-Log $text
        if ($t.Why -eq 'dropout' -or $t.Why -eq 'restored') { Write-Hit $text }
    }
}

function Format-Status([string] $Status) { [regex]::Replace($Status, '(?<=[a-z])(?=[A-Z])', ' ').ToLower() }
function Get-MinuteStart([datetime] $d) { $d.Date.AddHours($d.Hour).AddMinutes($d.Minute) }

# --- run -------------------------------------------------------------------------------------
function Invoke-Run {
    Initialize-Settings; Test-Settings
    if (-not (Test-Path -LiteralPath $S.LOG_DIR)) { New-Item -ItemType Directory -Path $S.LOG_DIR -Force | Out-Null }
    $old = Get-RunningPid $S.LOG_DIR
    if ($old -and $old -ne $PID) {
        Fail "already running (process $old, logging to $($S.LOG_DIR)). Stop it first with 'droptrace off', or Ctrl+C in its window."
    }
    $pidFile = Get-PidFile $S.LOG_DIR
    $stopFile = Get-StopFile $S.LOG_DIR
    Remove-Item -LiteralPath $stopFile -Force -ErrorAction SilentlyContinue
    [IO.File]::WriteAllText($pidFile, [string]$PID)
    $script:Echo = [Environment]::UserInteractive -and $Host.Name -eq 'ConsoleHost' -and -not $IsSystem

    foreach ($n in Get-Notes) { if ($script:Echo) { Write-Host "    Note: $n" } }
    $began = Get-Date
    $timeoutText = Format-Num (Get-Seconds $S.PING_TIMEOUT)
    Write-Log ("[{0}] MONITOR STARTED (DropTrace {1}, scripts, log format 2; targets {2}; ping every {3}s, timeout {4}s; traceroute every {5}s, {6} hops max; dropout after {7} missed in a row)" -f `
        (Get-Stamp), $DtVersion, $script:PingName, (Format-Num (Get-Seconds $S.PING_EVERY)), $timeoutText, $S.TRACE_EVERY, $S.TRACE_MAX_HOPS, $DropAfter)
    if ($script:Echo) { Write-Host "    Logging to $($S.LOG_DIR) - press Ctrl+C to stop" }
    # The service applies LOGS_READABLE_BY each time it starts, so a change to it
    # takes effect with 'droptrace off' and 'on' (as for any other setting).
    if ($IsSystem -and $script:ConfigPath -eq (Join-Path $SysDir $ConfName)) {
        $adminsOnly = $S.LOGS_READABLE_BY -eq 'admins'
        try { Set-DataDirAcl $adminsOnly; Protect-CustomLogDir $S.LOG_DIR $adminsOnly }
        catch { $null = $_ }   # install already checked the folder; the logs come first
    }
    Invoke-Cleanup $S.LOG_DIR

    $pinger = New-Object System.Net.NetworkInformation.Ping
    $traceEvery = [int]$S.TRACE_EVERY; $dropAfter = $DropAfter
    $everyMs = [int]((Get-Seconds $S.PING_EVERY) * 1000); $timeoutMs = [int]((Get-Seconds $S.PING_TIMEOUT) * 1000)
    $lastCleanup = Get-Date
    # This minute's pings in order: a reply time, or $null for a lost ping
    $script:Minute = New-Object System.Collections.ArrayList
    $misses = 0; $down = $false; $firstMiss = Get-Date
    $lastTrace = [datetime]::MinValue
    $script:MinuteStart = Get-MinuteStart (Get-Date); $day = (Get-Date).Date

    # The loop (and what it calls every second) uses .NET calls, not cmdlets, to
    # keep the event log's volume down: with module logging on, every cmdlet call
    # is an event 4103, which here would be several a second, all day. Script
    # block logging (4104) still records the script itself.
    try {
        while ($true) {
            try {
                $now = [datetime]::Now
                if (($now - $lastTrace).TotalSeconds -ge $traceEvery) {
                    if ($lastTrace -eq [datetime]::MinValue) { Write-Traceroute 'startup' }
                    elseif (-not $down) { Write-Traceroute 'scheduled' }
                    $lastTrace = $now
                }

                $watch = [Diagnostics.Stopwatch]::StartNew()
                $sentAt = [datetime]::Now; $sentStamp = Get-Stamp $sentAt
                $result = 'miss'; $msg = "no reply within ${timeoutText}s"; $rtt = 0
                try {
                    $reply = $pinger.Send($script:PingTarget, $timeoutMs)
                    $status = [string]$reply.Status
                    if ($status -eq 'Success') { $result = 'reply'; $rtt = [double]$reply.RoundtripTime }
                    elseif ($status -ne 'TimedOut') { $msg = Format-Status $status }
                } catch {
                    $msg = $_.Exception.Message
                    if ($_.Exception.InnerException) { $msg = $_.Exception.InnerException.Message }
                }
                $now = [datetime]::Now

                if ($result -eq 'reply') {
                    [void]$script:Minute.Add($rtt); $misses = 0
                    if ($down) {
                        $down = $false
                        Write-Log ("[{0}] *** CONNECTION RESTORED *** (down for {1})" -f $sentStamp, (Format-Dur ($sentAt - $firstMiss).TotalSeconds))
                        Write-Traceroute 'restored'
                    }
                } else {
                    $line = "[$sentStamp] MISSED $($script:PingName): $msg"
                    Write-Log $line
                    Write-Hit $line
                    [void]$script:Minute.Add($null); $misses++
                    if ($misses -eq 1) { $firstMiss = $sentAt }
                    if (-not $down -and $misses -ge $dropAfter) {
                        $down = $true
                        Write-Log ("[{0}] *** DROPOUT DETECTED *** (first missed ping at {1})" -f $sentStamp, $firstMiss.ToString('HH:mm:ss', $Inv))
                        Write-Traceroute 'dropout'
                    }
                }

                Complete-Traces

                # A new minute: write the summary for the one that just ended, into that day's file
                if ((Get-MinuteStart $now) -ne $script:MinuteStart) {
                    Write-Summary
                    $script:MinuteStart = Get-MinuteStart $now
                }

                # A new day, or an hour since the last: compress and prune old logs
                if ($now.Date -ne $day -or ($now - $lastCleanup).TotalHours -ge 1) {
                    $day = $now.Date; $lastCleanup = $now; Invoke-Cleanup $S.LOG_DIR
                }

                if ([IO.File]::Exists($stopFile)) { break }   # 'droptrace off'

                $wait = $everyMs - [int]$watch.ElapsedMilliseconds
                if ($wait -gt 0) { [Threading.Thread]::Sleep($wait) }
            } catch {
                # Never let one bad moment (a locked file, a deleted folder) stop the logger
                Start-Sleep -Seconds 1
                if (-not (Test-Path -LiteralPath $S.LOG_DIR)) { New-Item -ItemType Directory -Path $S.LOG_DIR -Force -ErrorAction SilentlyContinue | Out-Null }
            }
        }
    } finally {
        $end = Get-Date
        if ($down) {
            Write-Log ("[{0}] *** CONNECTION RESTORED *** (down for {1}) (the monitor stopped while it was down)" -f (Get-Stamp $end), (Format-Dur ($end - $firstMiss).TotalSeconds))
        }
        Write-Summary
        Write-Log ("[{0}] MONITOR STOPPED (ran for {1})" -f (Get-Stamp $end), (Format-Dur ($end - $began).TotalSeconds))
        Remove-Item -LiteralPath $pidFile, $stopFile -Force -ErrorAction SilentlyContinue
        $pinger.Dispose()
    }
}

# The SUMMARY line for the minute that's ending. Jitter is the average change between
# consecutive replies (a lost ping breaks the chain).
function Write-Summary {
    if ($script:Minute.Count -eq 0) { return }
    $sent = $script:Minute.Count; $r = 0; $sum = 0.0; $min = 0.0; $max = 0.0
    $jsum = 0.0; $jn = 0; $last = $null
    foreach ($v in $script:Minute) {
        if ($null -eq $v) { $last = $null; continue }
        $r++; $sum += $v
        if ($r -eq 1 -or $v -lt $min) { $min = $v }
        if ($v -gt $max) { $max = $v }
        if ($null -ne $last) { $jsum += [Math]::Abs($v - $last); $jn++ }
        $last = $v
    }
    $pct = [Math]::Round(($sent - $r) * 100.0 / $sent, 1, [MidpointRounding]::ToEven)
    $line = [string]::Format($Inv, 'SUMMARY {0} {1} - sent {2}, replies {3}, lost {4} ({5:0.0}%)',
        $script:MinuteStart.ToString('HH:mm', $Inv), $script:PingName, $sent, $r, ($sent - $r), $pct)
    if ($r) {
        $jit = if ($jn) { $jsum / $jn } else { 0 }
        $line += ', rtt min/avg/max {0}/{1}/{2} ms, jitter {3} ms' -f (Format-Ms $min), (Format-Ms ($sum / $r)), (Format-Ms $max), (Format-Ms $jit)
    }
    Write-Log ("[{0}] {1}" -f (Get-Stamp), $line) $script:MinuteStart
    $script:Minute.Clear()
}

# --- check -----------------------------------------------------------------------------------
function Invoke-Check([switch] $Quiet) {
    Initialize-Settings; Test-Settings
    if ($Quiet) { return }
    $found = if (Test-Path -LiteralPath $script:ConfigPath) { '' } else { ' - not found, using defaults' }
    Write-Output "Config OK ($($script:ConfigPath)$found)"
    Write-Output "  target:      $($script:PingName), every $($S.PING_EVERY)s (timeout $($S.PING_TIMEOUT)s)"
    Write-Output "  traceroute:  every $($S.TRACE_EVERY)s, icmp, max $($S.TRACE_MAX_HOPS) hops"
    Write-Output "  dropout:     after $DropAfter missed pings in a row"
    $readers = if ($S.LOGS_READABLE_BY -eq 'admins') { 'administrators only' } else { 'every user' }
    Write-Output "  logs:        $($S.LOG_DIR) (readable by $readers)"
    $age = if ($S.KEEP_DAYS -eq '0') { 'no age limit' } else { "after $($S.KEEP_DAYS) days" }
    $size = if ((Get-SizeSpec $S.MAX_LOG_SIZE).Off) { 'no size limit' } else { "at most $($S.MAX_LOG_SIZE)" }
    $free = if ((Get-SizeSpec $S.DISK_MIN_FREE).Off) { 'no free space limit' } else { "keep $($S.DISK_MIN_FREE) of the disk free" }
    Write-Output "  cleanup:     $age, $size, $free"
    foreach ($n in Get-Notes) { Write-Output "  note:        $n" }
}

# --- Scheduled tasks ----------------------------------------------------------------------------
function Get-NtTask([string] $Scope) {
    if ($Scope -eq 'System') { Get-ScheduledTask -TaskPath $TaskFolder -TaskName $SystemTask -ErrorAction SilentlyContinue }
    else { Get-ScheduledTask -TaskPath '\' -TaskName $UserTask -ErrorAction SilentlyContinue }
}

# -ExecutionPolicy Bypass stays while the scripts are unsigned (Windows'
# default policy refuses unsigned scripts). Only the per-user task hides its
# window: a SYSTEM task has none, and isn't hidden in Task Scheduler either, so
# it doesn't look like something trying not to be seen.
function Get-RunArguments([string] $Engine, [switch] $HiddenWindow) {
    $window = if ($HiddenWindow) { '-WindowStyle Hidden ' } else { '' }
    '-NoProfile -NonInteractive -ExecutionPolicy Bypass {0}-File "{1}" run' -f $window, $Engine
}

function Register-SystemTask([string] $Engine) {
    $action    = New-ScheduledTaskAction -Execute $PowerShellExe -Argument (Get-RunArguments $Engine) -WorkingDirectory $SysDir
    $trigger   = New-ScheduledTaskTrigger -AtStartup
    $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $settings  = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable `
        -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew
    Register-ScheduledTask -TaskPath $TaskFolder -TaskName $SystemTask -Action $action -Trigger $trigger -Principal $principal `
        -Settings $settings -Description "droptrace: logs internet dropouts to $SysDir\logs\default. $DtRepo" -Force | Out-Null
}

function Register-UserTask([string] $Engine) {
    $user = $Identity.Name
    # On Windows 11 a hidden PowerShell window can still show in Windows Terminal; conhost --headless avoids that
    if ([Environment]::OSVersion.Version.Build -ge 22000) {
        $action = New-ScheduledTaskAction -Execute 'conhost.exe' -Argument ('--headless "{0}" {1}' -f $PowerShellExe, (Get-RunArguments $Engine -HiddenWindow)) -WorkingDirectory $UsrDir
    } else {
        $action = New-ScheduledTaskAction -Execute $PowerShellExe -Argument (Get-RunArguments $Engine -HiddenWindow) -WorkingDirectory $UsrDir
    }
    $trigger   = New-ScheduledTaskTrigger -AtLogOn -User $user
    $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
    $settings  = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
        -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew -Hidden
    Register-ScheduledTask -TaskPath '\' -TaskName $UserTask -Action $action -Trigger $trigger -Principal $principal `
        -Settings $settings -Description "droptrace for ${user}: logs internet dropouts to $UsrDir\logs\default. $DtRepo" -Force | Out-Null
}

function Get-TaskStateText([string] $Scope) {
    $t = Get-NtTask $Scope
    if (-not $t) { return 'not installed' }
    switch ([string]$t.State) {
        'Running'  { 'running' }
        'Disabled' { 'off' }
        default    { 'stopped' }
    }
}

# --- PATH (so "droptrace" works in any new terminal) ------------------------------------------
function Get-EnvKey([string] $Scope) {
    if ($Scope -eq 'System') { [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey('SYSTEM\CurrentControlSet\Control\Session Manager\Environment', $true) }
    else { [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment') }
}
function Set-PathEntry([string] $Scope, [string] $Dir, [bool] $Present) {
    $key = Get-EnvKey $Scope
    try {
        $current = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $parts = @($current -split ';' | Where-Object { $_ -and $_.TrimEnd('\') -ne $Dir.TrimEnd('\') })
        if ($Present) { $parts += $Dir }
        $new = $parts -join ';'
        if ($new -ne $current) {
            $kind = if ($current) { $key.GetValueKind('Path') } else { [Microsoft.Win32.RegistryValueKind]::ExpandString }
            $key.SetValue('Path', $new, $kind)
            # Tell Windows the environment changed, so new terminals see it
            $target = if ($Scope -eq 'System') { 'Machine' } else { 'User' }
            [Environment]::SetEnvironmentVariable('DROPTRACE_REFRESH', '1', $target)
            [Environment]::SetEnvironmentVariable('DROPTRACE_REFRESH', $null, $target)
        }
    } finally { $key.Close() }
}

# --- Default config -----------------------------------------------------------------------------
function Get-DefaultConfig {
    # Kept identical to droptrace.conf by tools/build-scripts.sh: every edition
    # writes the same file. (A list of lines, not a here-string, so the engine
    # can itself be embedded in a here-string by the RMM install script.)
    @(
        '# DropTrace scripts configuration'
        '#'
        '# The scripts edition''s settings. Each one means the same, with the same'
        '# default and syntax, as the setting of the same name in the programs'''
        '# droptrace.conf; the scripts just have fewer. One setting per line, as'
        '# KEY="value". This file is read as data, never run.'
        '#'
        '# Every setting can also be set with an environment variable named DT_<KEY>,'
        '# e.g. DT_TARGETS="1.1.1.1 Cloudflare". Environment variables win over this file.'
        '#'
        '# After editing by hand, check it and restart (as root/administrator):'
        '#   droptrace check'
        '#   droptrace restart'
        ''
        '# The format of this file, so a newer DropTrace can upgrade it. DropTrace'
        '# keeps it up to date: don''t change it.'
        'CONFIG_VERSION="1"'
        ''
        '# ---- What to test ------------------------------------------------'
        ''
        '# The internet target to ping: an IP with an optional label, written the same way'
        '# as in droptrace.conf. The scripts ping one target: given a list, they use the'
        '# last one. Use an IP, so a DNS fault can''t look like a dropout. IPv4 by default;'
        '# an IPv6 address works too (ping6 / traceroute6 on Linux and macOS).'
        'TARGETS="8.8.8.8 Google"'
        ''
        '# Network interface to test from: e.g. eth0 (Linux) or en0 (macOS). Empty uses the'
        '# default route. Windows always uses the default route.'
        'INTERFACE=""'
        ''
        '# ---- Timing and thresholds ---------------------------------------'
        ''
        '# Seconds between pings (0.5 to 60).'
        'PING_EVERY="1"'
        ''
        '# Seconds to wait for each reply before it counts as lost. No more than PING_EVERY'
        '# (the scripts send one ping at a time).'
        'PING_TIMEOUT="1"'
        ''
        '# ---- Traceroute --------------------------------------------------'
        ''
        '# Seconds between scheduled traceroutes. One also runs at the start and end of'
        '# every dropout.'
        'TRACE_EVERY="300"'
        ''
        '# Maximum hops per traceroute.'
        'TRACE_MAX_HOPS="20"'
        ''
        '# Scripts only: traceroute probe type on Linux and macOS, icmp, udp or tcp. icmp'
        '# matches the programs'' traceroutes; where it isn''t allowed (Linux without root)'
        '# udp is used instead. Windows always uses icmp.'
        'TRACE_PROTOCOL="icmp"'
        ''
        '# ---- Logs and cleanup --------------------------------------------'
        ''
        '# Where the logs go. Empty uses the standard place for this system, the same'
        '# folder as the programs'' default profile, so a program carries on the history:'
        '#   Linux:   /var/log/droptrace/default           (run as a user: ~/.local/state/droptrace/default)'
        '#   Windows: C:\ProgramData\DropTrace\logs\default   (run as a user: %LOCALAPPDATA%\DropTrace\logs\default)'
        '#   macOS:   /Library/Logs/DropTrace/default       (run as a user: ~/Library/Logs/DropTrace/default)'
        'LOG_DIR=""'
        ''
        '# Delete days older than this. 0 keeps logs forever (disk space still applies).'
        'KEEP_DAYS="90"'
        ''
        '# Most space the logs may use, e.g. "1G". Oldest days go first. 0 means no limit.'
        'MAX_LOG_SIZE="0"'
        ''
        '# Delete the oldest days when the disk''s free space drops below this. A % of the'
        '# disk ("10%") or a size ("500M", "2G"). 0 turns this off. Today is never deleted.'
        'DISK_MIN_FREE="10%"'
        ''
        '# Who can read the logs and this config (they show your route to the internet'
        '# and when you were offline). users: every local user. admins: only'
        '# administrators (root) and the logger, for shared or managed machines. Applies'
        '# to the service (system) install; a per-user install''s folders are its own.'
        'LOGS_READABLE_BY="users"'
    ) -join "`r`n"
}

# Update-ConfigFormat brings an older config file to this format (CONFIG_VERSION,
# as the programs do; see docs/updating.md). Format 0 to 1 only adds the line.
function Update-ConfigFormat([string] $Path) {
    $v = $null
    foreach ($line in [IO.File]::ReadAllLines($Path)) {
        $m = [regex]::Match($line, '^\s*CONFIG_VERSION\s*=\s*"?(\d+)')
        if ($m.Success) { $v = [int]$m.Groups[1].Value }
    }
    if ($null -eq $v) {
        $text = [IO.File]::ReadAllText($Path).TrimEnd("`r", "`n")
        $add = "`r`n`r`n# The format of this file, so a newer DropTrace can upgrade it. DropTrace`r`n# keeps it up to date: don't change it.`r`nCONFIG_VERSION=""1""`r`n"
        [IO.File]::WriteAllText($Path, $text + $add, $Utf8)
        Say "Upgraded $Path to config format 1"
    } elseif ($v -gt 1) {
        throw "$Path was written by a newer DropTrace (config format $v; this version knows up to 1). Install that version again."
    }
}

function Set-ConfigValue([string] $Path, [string] $Key, [string] $Value) {
    $lines = New-Object System.Collections.Generic.List[string]
    $found = $false
    foreach ($line in [IO.File]::ReadAllLines($Path)) {
        if ($line -match ('^\s*' + $Key + '\s*=')) { $lines.Add(('{0}="{1}"' -f $Key, $Value)); $found = $true }
        else { $lines.Add($line) }
    }
    if (-not $found) { $lines.Add(('{0}="{1}"' -f $Key, $Value)) }
    [IO.File]::WriteAllText($Path, ($lines -join "`r`n") + "`r`n", $Utf8)
}

# --- install ------------------------------------------------------------------------------------
function Test-Interactive {
    if ($Yes -or $IsSystem -or -not [Environment]::UserInteractive -or $Host.Name -ne 'ConsoleHost') { return $false }
    foreach ($a in [Environment]::GetCommandLineArgs()) { if ($a -match '^-noni') { return $false } }
    return $true
}

function Read-Answer([string] $Prompt, [string] $Default) {
    $a = Read-Host ("{0} [{1}]" -f $Prompt, $Default)
    if ($a) { $a.Trim() } else { $Default }
}

# The DropTrace program (droptrace.exe, the MSI) runs as a Windows service and
# does the same job, writing to the same log folder: only one should run.
function Assert-NoProgram {
    if (Get-Service -Name 'droptrace' -ErrorAction SilentlyContinue) {
        Fail "the DropTrace program is installed on this PC (the 'droptrace' service). It does the same job and more, using the same log folder. Use it, or uninstall it before using the scripts."
    }
}

function Invoke-Install {
    Assert-NoProgram
    $given = Get-GivenSettings
    $mode = $Mode

    if (-not $mode -and $given.Count -eq 0 -and (Test-Interactive)) {
        Write-Output ''
        Write-Output "droptrace $DtVersion setup"
        Write-Output ''
        Write-Output '  1) Service        - runs in the background as SYSTEM and starts with Windows (needs administrator)'
        Write-Output '  2) Start at logon - runs in the background as you, from when you sign in'
        Write-Output "  3) On-demand      - you run 'droptrace run' when you want it"
        switch (Read-Answer 'Choose' '1') { '2' { $mode = 'StartAtLogon' } '3' { $mode = 'OnDemand' } default { $mode = 'Service' } }
        Read-Config (Get-ConfigPath); Set-PingTarget
        $given['TARGETS']   = Read-Answer 'Address to ping (an IP, then a label if you like)' (($script:PingTarget + ' ' + $script:PingLabel).Trim())
        $given['KEEP_DAYS'] = Read-Answer 'Days of logs to keep' $S.KEEP_DAYS
        Write-Output ''
    }

    if (-not $mode) {
        # Keep an existing background task when updating; otherwise pick by privilege
        if (Get-NtTask 'System') { $mode = 'Service' }
        elseif (-not $IsSystem -and (Get-NtTask 'User')) { $mode = 'StartAtLogon' }
        elseif ($IsAdmin) { $mode = 'Service' }
        else { $mode = 'OnDemand' }
    }
    switch -Regex ($mode) {
        '^service$'              { $mode = 'Service' }
        '^(startatlogon|logon)$' { $mode = 'StartAtLogon' }
        '^(ondemand|on-demand)$' { $mode = 'OnDemand' }
        default { Fail "-Mode must be Service, StartAtLogon or OnDemand (it's '$mode')" }
    }

    # Validate the given settings before touching anything
    foreach ($k in $given.Keys) { $S[$k] = $given[$k] }
    if (-not $S.LOG_DIR) { $S.LOG_DIR = Get-DefaultLogDir }
    Test-Settings

    if ($mode -eq 'Service' -and -not $IsAdmin) {
        if ((Test-Interactive) -and $PSCommandPath) {
            Write-Output 'The service needs administrator rights - asking Windows to run setup as administrator...'
            $argList = '-NoProfile -ExecutionPolicy Bypass -File "{0}" install -Mode Service -Yes -PauseAtEnd' -f $PSCommandPath
            foreach ($p in $ParamMap.Keys) {
                $k = $ParamMap[$p]
                if ($given.Contains($k) -and $given[$k]) { $argList += (' -{0} {1}' -f $p, (ConvertTo-CmdArg $given[$k])) }
            }
            $proc = Start-Process -FilePath $PowerShellExe -ArgumentList $argList -Verb RunAs -Wait -PassThru
            exit $proc.ExitCode
        }
        Fail 'the service needs administrator rights. Run PowerShell as Administrator and try again.'
    }
    if ($mode -eq 'StartAtLogon' -and $IsSystem) {
        Fail "StartAtLogon runs as the signed-in user, so it can't be set up from a SYSTEM account (such as an RMM). Use -Mode Service instead."
    }

    $scope = if ($mode -eq 'Service') { 'System' } elseif ($mode -eq 'StartAtLogon') { 'User' } elseif ($IsAdmin) { 'System' } else { 'User' }
    $dir = Get-DataDir $scope
    $prog = Get-ProgDir $scope
    if (-not $dir) { Fail 'no folder for per-user files (LOCALAPPDATA is not set)' }
    $engine = Join-Path $prog $EngineName
    $conf = Join-Path $dir $ConfName

    Say "Installing droptrace $DtVersion to $prog"
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    New-Item -ItemType Directory -Path $prog -Force | Out-Null
    if ($scope -eq 'System') { Protect-DataDir (Test-AdminsOnly $conf $given) }
    Move-OldLogs (Join-Path $dir 'logs\default')
    if ($PSCommandPath -and ((Resolve-Path -LiteralPath $PSCommandPath).Path -ne $engine)) {
        Copy-Item -LiteralPath $PSCommandPath -Destination $engine -Force
    }
    Unblock-File -LiteralPath $engine -ErrorAction SilentlyContinue
    $shim = "@echo off`r`n`"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe`" -NoProfile -ExecutionPolicy Bypass -File `"%~dp0$EngineName`" %*`r`n"
    [IO.File]::WriteAllText((Join-Path $prog 'droptrace.cmd'), $shim, (New-Object System.Text.ASCIIEncoding))
    Set-PathEntry $scope $prog $true
    if ($scope -eq 'System') {
        # Older versions kept the program in ProgramData, on the PATH
        Set-PathEntry $scope $SysDir $false
        Remove-Item -LiteralPath (Join-Path $SysDir $EngineName), (Join-Path $SysDir 'droptrace.cmd') -Force -ErrorAction SilentlyContinue
    }

    if (Test-Path -LiteralPath $conf) { Say "Keeping your existing config at $conf"; Update-ConfigFormat $conf }
    else {
        Say "Creating the config at $conf"
        [IO.File]::WriteAllText($conf, (Get-DefaultConfig) + "`r`n", $Utf8)
    }
    foreach ($k in $given.Keys) { Set-ConfigValue $conf $k $given[$k] }

    # Load the saved config the way the logger will, to be sure it's valid
    $env:DT_CONFIG = $conf
    foreach ($k in $Defaults.Keys) { $S[$k] = $Defaults[$k] }
    $script:PSBoundParameters_Copy = @{}
    Initialize-Settings; Test-Settings
    Remove-Item Env:\DT_CONFIG
    if ($scope -eq 'System') { Protect-CustomLogDir (Get-ScopeLogDir 'System') ($S.LOGS_READABLE_BY -eq 'admins') }

    switch ($mode) {
        'Service' {
            Say 'Setting up the scheduled task (runs as SYSTEM, starts with Windows)'
            Stop-NtRunning 'System'
            Register-SystemTask $engine
            Enable-NtTask 'System'
        }
        'StartAtLogon' {
            Say 'Setting up the scheduled task (runs as you, starts when you sign in)'
            Stop-NtRunning 'User'
            Register-UserTask $engine
            Enable-NtTask 'User'
        }
        'OnDemand' {
            if (Get-NtTask $scope) {
                Say 'Switching to on-demand: removing the scheduled task'
                Disable-NtTask $scope
                Unregister-ScheduledTask -TaskPath (Get-NtTask $scope).TaskPath -TaskName (Get-NtTask $scope).TaskName -Confirm:$false
            }
        }
    }

    Write-Output ''
    $env:DT_CONFIG = $conf
    Invoke-Check | ForEach-Object { '    ' + $_ }
    Remove-Item Env:\DT_CONFIG
    Write-Output ''
    if ($mode -eq 'OnDemand') {
        Write-Output '    Start logging: droptrace run   (Ctrl+C to stop)'
    } else {
        Write-Output '    Turn off:      droptrace off'
        Write-Output '    Turn on:       droptrace on'
    }
    Write-Output '    Status:        droptrace status'
    Write-Output "    Settings:      $conf"
    Write-Output ''
    Write-Output "    The 'droptrace' command works in new terminal windows. In this one, use: & '$($prog)\droptrace.cmd' status"
}

# --- on / off -----------------------------------------------------------------------------------
# Stop-Logger asks a running logger to stop (it finishes the minute's summary,
# closes an open dropout and writes MONITOR STOPPED itself), then ends the task.
# Only if it hasn't stopped after a few seconds is it ended outright, and then
# its MONITOR STOPPED line is written here.
function Stop-Logger([string] $Scope) {
    $logs = Get-ScopeLogDir $Scope
    $running = Get-RunningPid $logs
    if ($running -and $running -ne $PID) {
        $began = $null
        try { $began = (Get-Process -Id $running -ErrorAction Stop).StartTime } catch { $null = $_ }   # it may have just exited
        try { [IO.File]::WriteAllText((Get-StopFile $logs), '') } catch { $null = $_ }   # then it's ended outright below
        for ($i = 0; $i -lt 30 -and (Get-Process -Id $running -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 200 }
        if (Get-Process -Id $running -ErrorAction SilentlyContinue) {
            Stop-Process -Id $running -Force -ErrorAction SilentlyContinue
            if ($began) {
                $S.LOG_DIR = $logs
                Write-Log ("[{0}] MONITOR STOPPED (ran for {1})" -f (Get-Stamp), (Format-Dur ((Get-Date) - $began).TotalSeconds))
            }
        }
    }
    $t = Get-NtTask $Scope
    if ($t) { Stop-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName -ErrorAction SilentlyContinue }
    Remove-Item -LiteralPath (Get-PidFile $logs), (Get-StopFile $logs) -Force -ErrorAction SilentlyContinue
}

function Stop-NtRunning([string] $Scope) { Stop-Logger $Scope }

function Enable-NtTask([string] $Scope) {
    # Stop a running copy first, so after an update the new version is the one that runs
    Stop-NtRunning $Scope
    $t = Get-NtTask $Scope
    Enable-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName | Out-Null
    Start-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName
    for ($i = 0; $i -lt 10; $i++) {
        Start-Sleep -Seconds 1
        if ((Get-TaskStateText $Scope) -eq 'running') { break }
    }
    if ((Get-TaskStateText $Scope) -ne 'running') {
        $info = Get-ScheduledTaskInfo -TaskPath $t.TaskPath -TaskName $t.TaskName
        Fail "the scheduled task didn't start (last result: $($info.LastTaskResult)). Try running 'droptrace run' to see the error."
    }
    $when = if ($Scope -eq 'System') { 'Windows starts' } else { 'you sign in' }
    Say "droptrace is on, and will start automatically when $when"
}

function Disable-NtTask([string] $Scope) {
    $t = Get-NtTask $Scope
    Disable-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName | Out-Null
    Stop-Logger $Scope
}

function Get-ToggleScope {
    if ($IsAdmin -and (Get-NtTask 'System')) { return 'System' }
    if (-not $IsSystem -and (Get-NtTask 'User')) { return 'User' }
    return $null
}

function Invoke-On {
    Assert-NoProgram
    $scope = Get-ToggleScope
    if (-not $scope) {
        $script:Mode = if ($IsAdmin) { 'Service' } else { 'StartAtLogon' }
        Say 'Not set up to run in the background yet - installing'
        $script:Yes = $true
        Invoke-Install
        return
    }
    Enable-NtTask $scope
}

function Invoke-Off {
    $scope = Get-ToggleScope
    if (-not $scope) {
        if (-not $IsAdmin -and (Get-NtTask 'System')) { Fail 'the background task runs as SYSTEM: run this as Administrator to turn it off.' }
        Fail "droptrace isn't set up to run in the background, so there's nothing to turn off. (On-demand runs stop with Ctrl+C.)"
    }
    Disable-NtTask $scope
    $when = if ($scope -eq 'System') { 'Windows starts' } else { 'you sign in' }
    Say "droptrace is off, and won't start when $when until you turn it on again"
}

# --- status ---------------------------------------------------------------------------------------
function Invoke-Status {
    Initialize-Settings
    $dir = Get-ReadLogDir
    $running = Get-RunningPid $dir
    $file = Join-Path $dir (Get-DayName (Get-Date))
    $drops = 0; $lastEvent = ''; $lastSummary = ''
    if (Test-Path -LiteralPath $file) {
        $lines = Read-LogLines $file
        $drops = @($lines | Where-Object { $_ -like '*DROPOUT DETECTED*' }).Count
        $lastEvent = @($lines | Where-Object { $_ -like '*DROPOUT DETECTED*' -or $_ -like '*CONNECTION RESTORED*' }) | Select-Object -Last 1
        $lastSummary = @($lines | Where-Object { $_ -like '*SUMMARY*' }) | Select-Object -Last 1
    }
    if ($Short) {
        $line = '{0} | {1} dropout(s) today' -f $(if ($running) { 'Running' } else { 'Not running' }), $drops
        if ($lastSummary) { $line += ' | last minute: ' + ($lastSummary -replace '^.*SUMMARY ', '') }
        Write-Output $line
    } else {
        $service = Get-TaskStateText 'System'
        $userTask = Get-TaskStateText 'User'
        Write-Output "droptrace $DtVersion"
        Write-Output ("  logging:     " + $(if ($running) { "running (process $running)" } else { 'not running' }))
        Write-Output "  task:        $service (SYSTEM)$(if ($userTask -ne 'not installed') { ", $userTask (start at logon)" })"
        Write-Output ("  config:      " + $script:ConfigPath + $(if (Test-Path -LiteralPath $script:ConfigPath) { '' } else { ' (not found, using defaults)' }))
        Write-Output "  logs:        $dir"
        Write-Output "  today:       $drops dropout(s)"
        if ($lastEvent)   { Write-Output "  last event:  $lastEvent" }
        if ($lastSummary) { Write-Output "  last minute: $lastSummary" }
    }
    $script:StatusCode = if ($running) { 0 } else { 1 }
}

# --- collect --------------------------------------------------------------------------------------
function Invoke-Collect {
    if ($Days -lt 1) { Fail '-Days must be 1 or more' }
    Initialize-Settings
    $dir = Get-ReadLogDir
    if (-not (Test-Path -LiteralPath $dir)) { Fail "no logs found in $dir" }
    $cutoff = (Get-Date).AddDays( - ($Days - 1)).ToString('yyyy-MM-dd', $Inv)
    $files = @(Get-ChildItem -LiteralPath $dir -File | Where-Object {
            $m = [regex]::Match($_.Name, '^droptrace-(\d{4}-\d{2}-\d{2})\.')
            $m.Success -and $m.Groups[1].Value -ge $cutoff
        } | Sort-Object Name)
    if (-not $files) { Fail "no logs from the last $Days day(s) in $dir" }

    Write-Output "droptrace: dropouts and minutes with packet loss, last $Days day(s), $env:COMPUTERNAME"
    $hits = foreach ($f in $files) {
        Read-LogLines $f.FullName | Where-Object { $_ -match 'DROPOUT|RESTORED|SUMMARY .*lost [1-9]' }
    }
    if ($hits) { $hits | ForEach-Object { Write-Output $_ } } else { Write-Output '(none - no dropouts or packet loss logged)' }

    # An administrator's copy (SYSTEM's %TEMP% is C:\Windows\Temp, where anyone can
    # make files) goes in a folder only administrators can open; a person's own
    # in their own %TEMP%.
    $work = $env:TEMP
    if ($IsAdmin) {
        $work = Join-Path $SysDir 'exports'
        Protect-ExportsDir
    }
    $dest = $Out
    $kind = if ($Viewer) { 'viewer' } else { 'logs' }
    if (-not $dest) {
        $dest = Join-Path $work ('droptrace-{0}-{1}-{2}.zip' -f $kind, $env:COMPUTERNAME, (Get-Date).ToString('yyyyMMdd-HHmmss', $Inv))
    }
    if ($dest -notlike '*.zip') { $dest += '.zip' }
    # Copy first, so files the logger is writing to can still be zipped
    $staging = Join-Path $work ('droptrace-collect-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $staging -Force | Out-Null
    try {
        $into = $staging
        if ($Viewer) {
            $into = Join-Path $staging 'logs'
            New-Item -ItemType Directory -Path $into -Force | Out-Null
        }
        foreach ($f in $files) { Copy-Item -LiteralPath $f.FullName -Destination $into }
        if ($Viewer) { Write-ViewerManifest $staging $into }
        Compress-Archive -Path (Join-Path $staging '*') -DestinationPath $dest -Force
    } finally { Remove-Item -LiteralPath $staging -Recurse -Force -ErrorAction SilentlyContinue }
    Write-Output ''
    if ($Viewer) { Write-Output "DropTrace Viewer export saved to: $dest" } else { Write-Output "Logs saved to: $dest" }
}

# A DropTrace Viewer export's manifest.json (docs/viewer.md): what made it, the
# time zone, and each log's SHA-256, written as UTF-8 without a byte order mark.
function Write-ViewerManifest([string] $Staging, [string] $LogsDir) {
    $tz = [TimeZoneInfo]::Local
    $iana = ''
    $convert = [TimeZoneInfo].GetMethod('TryConvertWindowsIdToIanaId', [type[]]@([string], [string].MakeByRefType()))
    if ($convert) {
        $ianaId = [ref]''
        if ([TimeZoneInfo]::TryConvertWindowsIdToIanaId($tz.Id, $ianaId)) { $iana = $ianaId.Value }
    }
    $now = [DateTimeOffset]::Now
    $from = [DateTimeOffset]::new((Get-Date).Date.AddDays( - ($Days - 1)))
    $list = foreach ($f in Get-ChildItem -LiteralPath $LogsDir -File | Sort-Object Name) {
        [ordered]@{ name = 'logs/' + $f.Name; size = $f.Length; sha256 = (Get-FileHash -LiteralPath $f.FullName -Algorithm SHA256).Hash.ToLowerInvariant() }
    }
    $manifest = [ordered]@{
        kind       = 'droptrace-viewer-export'
        format     = 1
        version    = $DtVersion
        edition    = 'scripts'
        made       = $now.ToUnixTimeSeconds()
        from       = $from.ToUnixTimeSeconds()
        to         = $now.ToUnixTimeSeconds()
        host       = $env:COMPUTERNAME
        time_zone  = $iana
        zone_name  = ''
        utc_offset = [int]$tz.GetUtcOffset($now.DateTime).TotalSeconds
        files      = @($list)
    }
    $json = ConvertTo-Json -InputObject $manifest -Depth 4
    [IO.File]::WriteAllText((Join-Path $Staging 'manifest.json'), $json, (New-Object Text.UTF8Encoding $false))
}

# --- uninstall ------------------------------------------------------------------------------------
function Invoke-Uninstall {
    $scopes = @()
    if ($IsAdmin) { $scopes += 'System' }
    if (-not $IsSystem -and $UsrDir) { $scopes += 'User' }
    if (-not $IsAdmin -and (Get-NtTask 'System')) {
        Write-Output 'Note: the SYSTEM scheduled task is installed. Run uninstall as Administrator to remove it.'
    }
    foreach ($scope in $scopes) {
        $dir = Get-DataDir $scope
        $prog = Get-ProgDir $scope
        Stop-Logger $scope
        $t = Get-NtTask $scope
        if ($t) {
            Say "Removing the $(if ($scope -eq 'System') { 'SYSTEM' } else { 'start-at-logon' }) scheduled task"
            Unregister-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName -Confirm:$false
        }
        Set-PathEntry $scope $prog $false
        Remove-Item -LiteralPath (Join-Path $prog $EngineName), (Join-Path $prog 'droptrace.cmd') -Force -ErrorAction SilentlyContinue
        if ($scope -eq 'System') {
            # The program folder, and Program Files\DropTrace unless the programs (MSI) use it
            foreach ($d in $prog, (Split-Path $prog -Parent)) {
                if ((Test-Path -LiteralPath $d) -and -not (Get-ChildItem -LiteralPath $d -Force -ErrorAction SilentlyContinue)) { Remove-Item -LiteralPath $d -Force -ErrorAction SilentlyContinue }
            }
        }
        if (-not (Test-Path -LiteralPath $dir)) { continue }
        Set-PathEntry $scope $dir $false
        $conf = Join-Path $dir $ConfName
        $S.LOG_DIR = ''
        Read-Config $conf
        $std = Join-Path $dir 'logs\default'
        $logs = if ($S.LOG_DIR) { $S.LOG_DIR } else { $std }
        Remove-Item -LiteralPath (Join-Path $dir $EngineName), (Join-Path $dir 'droptrace.cmd') -Force -ErrorAction SilentlyContinue
        if ($Purge) {
            # The standard folder goes whole; a LOG_DIR of your own keeps everything but DropTrace's files
            if ($logs -eq $std) {
                Remove-Item -LiteralPath $logs -Recurse -Force -ErrorAction SilentlyContinue
                $parent = Split-Path $logs -Parent
                if (-not (Get-ChildItem -LiteralPath $parent -Force -ErrorAction SilentlyContinue)) { Remove-Item -LiteralPath $parent -Force -ErrorAction SilentlyContinue }
            } elseif (Test-Path -LiteralPath $logs) {
                Get-ChildItem -LiteralPath $logs -File -Force -ErrorAction SilentlyContinue | Where-Object { $_.Name -like 'droptrace-*.log*' -or $_.Name -like '.droptrace.*' } | Remove-Item -Force -ErrorAction SilentlyContinue
            }
            Remove-Item -LiteralPath $conf -Force -ErrorAction SilentlyContinue
            if (-not (Get-ChildItem -LiteralPath $dir -Force -ErrorAction SilentlyContinue)) { Remove-Item -LiteralPath $dir -Force -ErrorAction SilentlyContinue }
            Say "Uninstalled from $dir, and its config and logs were deleted"
        } else {
            Say "Uninstalled from $dir. Your config and logs were kept:"
            Write-Output "    $conf"
            Write-Output "    $logs"
            Write-Output '    To delete them too, run the uninstall again with -Purge, or remove them yourself.'
        }
    }
}

# --- help -----------------------------------------------------------------------------------------
function Show-Help {
    @"
droptrace $DtVersion - log internet dropouts, with traceroutes captured as they happen

Usage: droptrace <command> [options]

Commands:
  run         Log in this window until you press Ctrl+C (no administrator needed)
  on | start  Start logging in the background, and start it automatically:
                as an administrator, the SYSTEM task (starts with Windows);
                as a normal user, your own task (starts when you sign in)
  off | stop  Stop logging in the background, and don't start it automatically
  restart     Stop and start it again, e.g. after editing the config
  status      Is it running, and today's dropouts. Add -Short for one line
  check       Check the config and show the settings in use
  collect     Show recent dropouts and save the logs to a zip file
                -Days N (default 7)   -Out C:\path\file.zip
                -Viewer   save a DropTrace Viewer export instead (opens in the Viewer)
  install     Install or update. Asks questions when run with no options
                -Mode Service|StartAtLogon|OnDemand   -Yes (don't ask)   plus any setting below
  uninstall   Remove it (keeps your config and logs; add -Purge to delete them)
  cleanup     Compress and prune old logs now (also happens automatically)

Settings (for run, check and install; install saves them to the config):
  -Target 'IP [LABEL]'   -PingEvery SECONDS   -PingTimeout SECONDS   -TraceEvery SECONDS
  -TraceMaxHops N   -KeepDays N   -MaxLogSize SIZE   -DiskMinFree SIZE|PCT   -LogDir PATH

$DtRepo
"@
}

# --- Main -----------------------------------------------------------------------------------------
$PSBoundParameters_Copy = @{}
foreach ($k in $PSBoundParameters.Keys) { $PSBoundParameters_Copy[$k] = $PSBoundParameters[$k] }
$exitCode = 0
try {
    switch ($Command.ToLower()) {
        'run'            { Invoke-Run }
        'on'             { Invoke-On }
        'off'            { Invoke-Off }
        'start'          { Invoke-On }      # the programs' words for on and off
        'stop'           { Invoke-Off }
        'restart'        { Invoke-Off; Invoke-On }
        'status'         { Invoke-Status; $exitCode = $script:StatusCode }
        'check'          { Invoke-Check }
        'cleanup'        { Initialize-Settings; Test-Settings; Invoke-Cleanup (Get-ReadLogDir) }
        'collect'        { Invoke-Collect }
        'install'        { Invoke-Install }
        'uninstall'      { Invoke-Uninstall }
        'default-config' { Get-DefaultConfig }
        'version'        { "droptrace $DtVersion" }
        { $_ -in 'help', '-h', '--help', '/?' } { Show-Help }
        default          { Show-Help; $exitCode = 1 }
    }
} catch {
    [Console]::Error.WriteLine("droptrace: " + $_.Exception.Message)
    $exitCode = 1
}
if ($PauseAtEnd) { Write-Output ''; Read-Host 'Press Enter to close' | Out-Null }
exit $exitCode
