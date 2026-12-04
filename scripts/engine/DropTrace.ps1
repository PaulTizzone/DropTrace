<#
.SYNOPSIS
  droptrace - log internet dropouts, with traceroutes captured as they happen.
  Engine for Windows. Works with the Windows PowerShell 5.1 built into Windows 10/11
  and Server 2016+, and with PowerShell 7.

.DESCRIPTION
  Pings one target every PING_EVERY seconds and writes two logs a day:
    droptrace-YYYY-MM-DD.log       everything: a SUMMARY line each minute (sent,
                                   replies, lost, loss %, min/avg/max latency), every
                                   missed ping, DROPOUT / RESTORED markers, and a
                                   traceroute every TRACE_EVERY seconds plus one at
                                   each dropout and recovery
    droptrace-YYYY-MM-DD.hits.log  just the failures: each lost ping, and the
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
    [int]    $Days = 7,
    [string] $Out,
    [switch] $Short,
    [switch] $Purge,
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

$SysDir = Join-Path $env:ProgramData 'DropTrace'
$UsrDir = if ($env:LOCALAPPDATA) { Join-Path $env:LOCALAPPDATA 'DropTrace' } else { $null }
$ScopeDir = if ($IsAdmin -or -not $UsrDir) { $SysDir } else { $UsrDir }

# --- Settings ------------------------------------------------------------------------
# The scripts' own settings, from droptrace-scripts.conf (the programs use droptrace.conf).
$Defaults = [ordered]@{
    TARGET         = '8.8.8.8'
    PING_EVERY     = '2'
    PING_TIMEOUT   = '1'
    INTERFACE      = ''
    TRACE_EVERY    = '300'
    TRACE_MAX_HOPS = '20'
    TRACE_PROTOCOL = 'udp'
    LOG_DIR        = ''
    KEEP_DAYS      = '90'
    MAX_LOG_SIZE   = '0'
    DISK_MIN_FREE  = '10%'
}
$S = [ordered]@{}
foreach ($k in $Defaults.Keys) { $S[$k] = $Defaults[$k] }
$ParamMap = [ordered]@{
    Target = 'TARGET'; PingEvery = 'PING_EVERY'; PingTimeout = 'PING_TIMEOUT'; Interface = 'INTERFACE'
    TraceEvery = 'TRACE_EVERY'; TraceMaxHops = 'TRACE_MAX_HOPS'; TraceProtocol = 'TRACE_PROTOCOL'
    LogDir = 'LOG_DIR'; KeepDays = 'KEEP_DAYS'; MaxLogSize = 'MAX_LOG_SIZE'; DiskMinFree = 'DISK_MIN_FREE'
}
$DropAfter = 3   # missed pings in a row before a dropout (the programs' default EVENT_DROPOUT)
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

# Settings given as parameters (-Target 1.1.1.1 -KeepDays 30 ...), as KEY=value pairs
function Get-GivenSettings {
    $given = [ordered]@{}
    foreach ($p in $ParamMap.Keys) {
        if ($PSBoundParameters_Copy.ContainsKey($p)) { $given[$ParamMap[$p]] = [string]$PSBoundParameters_Copy[$p] }
    }
    return $given
}

function Get-DefaultLogDir { Join-Path $ScopeDir 'logs' }

# TARGET is one IP. Given a list ("8.8.8.8 Google, 1.1.1.1 ...", the older -Targets
# style), the first address is used.
$PingTarget = ''
function Set-PingTarget {
    $first = ($S.TARGET -split ',')[0].Trim()
    $script:PingTarget = (($first -split '\s+')[0]).Trim('[', ']')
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
    $free = Get-SizeSpec $S.DISK_MIN_FREE
    if (-not $free) { Fail "DISK_MIN_FREE must be a % like 10%, a size like 500M or 2G, or 0 (it's '$($S.DISK_MIN_FREE)')" }
    if ($free.Pct -ge 100) { Fail 'DISK_MIN_FREE must be below 100%' }
    Set-PingTarget
    if ($script:PingTarget -notmatch '^[0-9A-Fa-f][0-9A-Fa-f.:]*$') { Fail "TARGET must be an IP address (it's '$($S.TARGET)')" }
    if ($S.TRACE_PROTOCOL -notmatch '^(udp|icmp|tcp)$') { Fail "TRACE_PROTOCOL must be udp, icmp or tcp (it's '$($S.TRACE_PROTOCOL)')" }
    if (-not [IO.Path]::IsPathRooted($S.LOG_DIR)) { Fail "LOG_DIR must be a full path (it's '$($S.LOG_DIR)')" }
}

function Get-Notes {
    $notes = @()
    if ($S.INTERFACE) { $notes += "INTERFACE is set to '$($S.INTERFACE)', but Windows always uses the default route, so it's ignored" }
    if ($S.TRACE_PROTOCOL -ne 'icmp') { $notes += "traceroutes on Windows always use icmp" }
    return $notes
}

# --- Time and log helpers --------------------------------------------------------------
function Get-Stamp([datetime] $When = (Get-Date)) {
    $o = [TimeZoneInfo]::Local.GetUtcOffset($When)
    $sign = if ($o -lt [TimeSpan]::Zero) { '-' } else { '+' }
    '{0} {1}{2:00}{3:00}' -f $When.ToString('yyyy-MM-dd HH:mm:ss', $Inv), $sign, [Math]::Abs($o.Hours), [Math]::Abs($o.Minutes)
}
function Get-DayName([datetime] $When, [string] $Ext = '.log') { 'droptrace-' + $When.ToString('yyyy-MM-dd', $Inv) + $Ext }

function Add-LogText([string] $File, [string] $Text) {
    for ($i = 0; $i -lt 10; $i++) {
        try { [IO.File]::AppendAllText($File, $Text + "`r`n", $Utf8); break }
        catch { Start-Sleep -Milliseconds 50 }   # another process briefly has the file open
    }
}

$script:Echo = $false
# The verbose log
function Write-Log([string] $Text, [datetime] $FileDate = (Get-Date)) {
    Add-LogText (Join-Path $S.LOG_DIR (Get-DayName $FileDate)) $Text
    if ($script:Echo) { Write-Host $Text }
}
# The hits log: raw failures only
function Write-Hit([string] $Text) {
    Add-LogText (Join-Path $S.LOG_DIR (Get-DayName (Get-Date) '.hits.log')) $Text
}

function Read-LogLines([string] $Path) {
    $fs = New-Object IO.FileStream($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite)
    $stream = $fs
    if ($Path -like '*.gz') { $stream = New-Object IO.Compression.GZipStream($fs, [IO.Compression.CompressionMode]::Decompress) }
    $reader = New-Object IO.StreamReader($stream)
    try { return ($reader.ReadToEnd() -split "`r?`n") } finally { $reader.Dispose(); $fs.Dispose() }
}

function Get-PidFile([string] $Dir) { Join-Path $Dir '.droptrace.pid' }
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
        $sysLogs = Join-Path $SysDir 'logs'
        if (Test-Path -LiteralPath $sysLogs) { return $sysLogs }
    }
    return $S.LOG_DIR
}

# --- Log cleanup ------------------------------------------------------------------------------
# Past days are compressed. Then, oldest days first and never today:
#   KEEP_DAYS      days older than this are deleted
#   MAX_LOG_SIZE   days are deleted while the logs use more than this
#   DISK_MIN_FREE  days are deleted while the disk has less free space than this
function Compress-LogFile([string] $Path) {
    $dest = $Path + '.gz'
    $n = 1
    while (Test-Path -LiteralPath $dest) { $dest = $Path -replace '\.log$', ".$n.log.gz"; $n++ }
    $in = New-Object IO.FileStream($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite)
    $outFile = [IO.File]::Create($dest)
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
    foreach ($f in Get-ChildItem -LiteralPath $Dir -File) {
        $m = [regex]::Match($f.Name, '^droptrace-(\d{4}-\d{2}-\d{2})\.')
        if (-not $m.Success) { continue }
        $day = $m.Groups[1].Value
        try {
            if ($day -ne $today -and $f.Name -like '*.log') { Compress-LogFile $f.FullName }
        } catch { }
        if (-not $days.ContainsKey($day)) { $days[$day] = 0 }
    }
    # Each day's size, oldest first
    $list = New-Object System.Collections.ArrayList
    $total = 0
    foreach ($day in ($days.Keys | Sort-Object)) {
        $size = 0
        foreach ($f in Get-ChildItem -LiteralPath $Dir -File -Filter "droptrace-$day.*") { $size += $f.Length }
        [void]$list.Add(@{ Day = $day; Size = $size }); $total += $size
    }
    $log = ($Dir -eq $S.LOG_DIR)
    $remove = {
        param($d, $why)
        Get-ChildItem -LiteralPath $Dir -File -Filter "droptrace-$($d.Day).*" | Remove-Item -Force -ErrorAction SilentlyContinue
        $script:CleanupTotal -= $d.Size
        if ($log) { Write-Log ("[{0}] CLEANUP deleted {1}: {2}" -f (Get-Stamp), $d.Day, $why) }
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
            & $remove $list[0] "logs over MAX_LOG_SIZE ($($S.MAX_LOG_SIZE))"; $list.RemoveAt(0)
        }
    }
    $free = Get-SizeSpec $S.DISK_MIN_FREE
    if ($free) {
        while ($list.Count -and $list[0].Day -lt $today -and (Test-LowSpace $free $Dir)) {
            & $remove $list[0] "disk free space below DISK_MIN_FREE ($($S.DISK_MIN_FREE))"; $list.RemoveAt(0)
        }
    }
}

# --- Traceroute (runs in the background, one probe per hop) ---------------------------------
$TraceScript = {
    param($Target, $MaxHops)
    $inv = [Globalization.CultureInfo]::InvariantCulture
    $lines = New-Object System.Collections.Generic.List[string]
    $lines.Add(('traceroute to {0}, {1} hops max' -f $Target, $MaxHops))
    $pinger = New-Object System.Net.NetworkInformation.Ping
    $buffer = New-Object byte[] 32
    for ($ttl = 1; $ttl -le $MaxHops; $ttl++) {
        $options = New-Object System.Net.NetworkInformation.PingOptions($ttl, $true)
        $watch = [Diagnostics.Stopwatch]::StartNew()
        try {
            $reply = $pinger.Send($Target, 1000, $buffer, $options)
        } catch {
            $msg = $_.Exception.Message
            if ($_.Exception.InnerException) { $msg = $_.Exception.InnerException.Message }
            $lines.Add(('{0,2}  error: {1}' -f $ttl, $msg))
            break
        }
        $ms = $watch.Elapsed.TotalMilliseconds
        $status = [string]$reply.Status
        if ($status -eq 'Success' -or $status -eq 'TtlExpired') {
            $lines.Add([string]::Format($inv, '{0,2}  {1}  {2:0.0} ms', $ttl, $reply.Address, $ms))
            if ($status -eq 'Success') { break }
        } else {
            $lines.Add(('{0,2}  *' -f $ttl))
        }
    }
    $pinger.Dispose()
    $lines -join "`r`n"
}

$script:Traces = New-Object System.Collections.ArrayList
# Start-Trace <why> [-Hit]: a traceroute into the verbose log, and with -Hit the hits log too
function Start-Trace([string] $Label, [switch] $Hit) {
    if ($script:Traces.Count -ge 5) { return }   # never pile up
    $ps = [PowerShell]::Create()
    [void]$ps.AddScript($TraceScript.ToString()).AddArgument($script:PingTarget).AddArgument([int]$S.TRACE_MAX_HOPS)
    $item = New-Object PSObject -Property @{ PS = $ps; Handle = $ps.BeginInvoke(); Label = $Label; Start = (Get-Stamp); Hit = [bool]$Hit }
    [void]$script:Traces.Add($item)
}
function Complete-Traces {
    foreach ($t in @($script:Traces)) {
        if (-not $t.Handle.IsCompleted) { continue }
        try { $result = ($t.PS.EndInvoke($t.Handle) | ForEach-Object { [string]$_ }) -join "`r`n" }
        catch { $result = 'traceroute failed: ' + $_.Exception.Message }
        $t.PS.Dispose()
        $script:Traces.Remove($t)
        $body = (($result -split "`r?`n") | ForEach-Object { '    ' + $_ }) -join "`r`n"
        Write-Log ("[{0}] TRACEROUTE ({1})`r`n{2}`r`n[{3}] TRACEROUTE end" -f $t.Start, $t.Label, $body, (Get-Stamp))
        if ($t.Hit) { Write-Hit ("[{0}] traceroute`r`n{1}" -f $t.Start, $body) }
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
    [IO.File]::WriteAllText($pidFile, [string]$PID)
    $script:Echo = [Environment]::UserInteractive -and $Host.Name -eq 'ConsoleHost' -and -not $IsSystem

    $notes = Get-Notes
    $noteText = if ($notes) { ' (' + ($notes -join '; ') + ')' } else { '' }
    Write-Log ("[{0}] Logging started (droptrace scripts {1}) - target {2}, ping every {3}s (timeout {4}s), summary every minute, traceroute every {5}s, dropout after {6} missed pings{7}" -f `
        (Get-Stamp), $DtVersion, $script:PingTarget, $S.PING_EVERY, $S.PING_TIMEOUT, $S.TRACE_EVERY, $DropAfter, $noteText)
    if ($script:Echo) { Write-Host "    Logging to $($S.LOG_DIR) - press Ctrl+C to stop" }
    Invoke-Cleanup $S.LOG_DIR

    $pinger = New-Object System.Net.NetworkInformation.Ping
    $traceEvery = [int]$S.TRACE_EVERY; $dropAfter = $DropAfter
    $everyMs = [int]((Get-Seconds $S.PING_EVERY) * 1000); $timeoutMs = [int]((Get-Seconds $S.PING_TIMEOUT) * 1000)
    $lastCleanup = Get-Date
    $rtts = New-Object System.Collections.Generic.List[double]
    $lost = 0; $misses = 0; $down = $false; $firstMiss = Get-Date
    $lastTrace = [datetime]::MinValue
    $minute = Get-MinuteStart (Get-Date); $day = (Get-Date).Date

    try {
        while ($true) {
            try {
                $now = Get-Date
                if (($now - $lastTrace).TotalSeconds -ge $traceEvery) { Start-Trace 'scheduled'; $lastTrace = $now }

                $watch = [Diagnostics.Stopwatch]::StartNew()
                $result = 'miss'; $msg = ''; $rtt = 0
                try {
                    $reply = $pinger.Send($script:PingTarget, $timeoutMs)
                    $status = [string]$reply.Status
                    if ($status -eq 'Success') { $result = 'reply'; $rtt = [double]$reply.RoundtripTime }
                    elseif ($status -ne 'TimedOut') { $result = 'error'; $msg = Format-Status $status }
                } catch {
                    $result = 'error'; $msg = $_.Exception.Message
                    if ($_.Exception.InnerException) { $msg = $_.Exception.InnerException.Message }
                }
                $now = Get-Date

                if ($result -eq 'reply') {
                    $rtts.Add($rtt); $misses = 0
                    if ($down) {
                        $down = $false
                        Write-Log ("[{0}] *** CONNECTION RESTORED *** (down for {1}s)" -f (Get-Stamp), [int]($now - $firstMiss).TotalSeconds)
                        Start-Trace 'recovered' -Hit
                    }
                } else {
                    if ($result -eq 'miss') {
                        Write-Log ("[{0}] MISSED (no reply within {1}s)" -f (Get-Stamp), $S.PING_TIMEOUT)
                        Write-Hit ("[{0}] {1} no reply within {2}s" -f (Get-Stamp), $script:PingTarget, $S.PING_TIMEOUT)
                    } else {
                        Write-Log ("[{0}] ERROR {1}" -f (Get-Stamp), $msg)
                        Write-Hit ("[{0}] {1} {2}" -f (Get-Stamp), $script:PingTarget, $msg)
                    }
                    $lost++; $misses++
                    if ($misses -eq 1) { $firstMiss = $now }
                    if (-not $down -and $misses -ge $dropAfter) {
                        $down = $true
                        Write-Log ("[{0}] *** DROPOUT DETECTED *** (first missed ping at {1})" -f (Get-Stamp), $firstMiss.ToString('HH:mm:ss', $Inv))
                        Start-Trace 'dropout' -Hit
                    }
                }

                Complete-Traces

                # A new minute: write the summary for the one that just ended, into that day's file
                if ((Get-MinuteStart $now) -ne $minute) {
                    $sent = $rtts.Count + $lost
                    $pct = if ($sent) { $lost * 100.0 / $sent } else { 0 }
                    $stats = [string]::Format($Inv, 'sent {0}, replies {1}, lost {2} ({3:0.0}%)', $sent, $rtts.Count, $lost, $pct)
                    if ($rtts.Count) {
                        $m = $rtts | Measure-Object -Minimum -Average -Maximum
                        $stats += [string]::Format($Inv, ', rtt min/avg/max {0:0.0}/{1:0.0}/{2:0.0} ms', $m.Minimum, $m.Average, $m.Maximum)
                    }
                    Write-Log ("[{0}] SUMMARY {1} - {2}" -f (Get-Stamp), $minute.ToString('HH:mm', $Inv), $stats) $minute
                    $rtts.Clear(); $lost = 0
                    $minute = Get-MinuteStart $now
                }

                # A new day, or an hour since the last: compress and prune old logs
                if ($now.Date -ne $day -or ($now - $lastCleanup).TotalHours -ge 1) {
                    $day = $now.Date; $lastCleanup = $now; Invoke-Cleanup $S.LOG_DIR
                }

                $wait = $everyMs - [int]$watch.ElapsedMilliseconds
                if ($wait -gt 0) { Start-Sleep -Milliseconds $wait }
            } catch {
                # Never let one bad moment (a locked file, a deleted folder) stop the logger
                Start-Sleep -Seconds 1
                if (-not (Test-Path -LiteralPath $S.LOG_DIR)) { New-Item -ItemType Directory -Path $S.LOG_DIR -Force -ErrorAction SilentlyContinue | Out-Null }
            }
        }
    } finally {
        Write-Log ("[{0}] Logging stopped" -f (Get-Stamp))
        Remove-Item -LiteralPath $pidFile -Force -ErrorAction SilentlyContinue
        $pinger.Dispose()
    }
}

# --- check -----------------------------------------------------------------------------------
function Invoke-Check([switch] $Quiet) {
    Initialize-Settings; Test-Settings
    if ($Quiet) { return }
    $found = if (Test-Path -LiteralPath $script:ConfigPath) { '' } else { ' - not found, using defaults' }
    Write-Output "Config OK ($($script:ConfigPath)$found)"
    Write-Output "  target:      $($script:PingTarget), every $($S.PING_EVERY)s (timeout $($S.PING_TIMEOUT)s)"
    Write-Output "  traceroute:  every $($S.TRACE_EVERY)s, icmp, max $($S.TRACE_MAX_HOPS) hops"
    Write-Output "  dropout:     after $DropAfter missed pings in a row"
    Write-Output "  logs:        $($S.LOG_DIR)"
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

function Get-RunArguments([string] $Engine) {
    '-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File "{0}" run' -f $Engine
}

function Register-SystemTask([string] $Engine) {
    $action    = New-ScheduledTaskAction -Execute $PowerShellExe -Argument (Get-RunArguments $Engine) -WorkingDirectory $SysDir
    $trigger   = New-ScheduledTaskTrigger -AtStartup
    $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $settings  = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable `
        -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew -Hidden
    Register-ScheduledTask -TaskPath $TaskFolder -TaskName $SystemTask -Action $action -Trigger $trigger -Principal $principal `
        -Settings $settings -Description "droptrace: logs internet dropouts to $SysDir\logs. $DtRepo" -Force | Out-Null
}

function Register-UserTask([string] $Engine) {
    $user = $Identity.Name
    # On Windows 11 a hidden PowerShell window can still show in Windows Terminal; conhost --headless avoids that
    if ([Environment]::OSVersion.Version.Build -ge 22000) {
        $action = New-ScheduledTaskAction -Execute 'conhost.exe' -Argument ('--headless "{0}" {1}' -f $PowerShellExe, (Get-RunArguments $Engine)) -WorkingDirectory $UsrDir
    } else {
        $action = New-ScheduledTaskAction -Execute $PowerShellExe -Argument (Get-RunArguments $Engine) -WorkingDirectory $UsrDir
    }
    $trigger   = New-ScheduledTaskTrigger -AtLogOn -User $user
    $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
    $settings  = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
        -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew -Hidden
    Register-ScheduledTask -TaskPath '\' -TaskName $UserTask -Action $action -Trigger $trigger -Principal $principal `
        -Settings $settings -Description "droptrace for ${user}: logs internet dropouts to $UsrDir\logs. $DtRepo" -Force | Out-Null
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
        '# The scripts edition''s own settings (the programs use droptrace.conf instead).'
        '# One setting per line, as KEY="value". This file is read as data, never run.'
        '# Every setting can also be set with an environment variable named DT_<KEY>,'
        '# e.g. DT_TARGET="1.1.1.1". Environment variables win over this file.'
        '#'
        '# After editing by hand, check it and restart (as root/administrator):'
        '#   droptrace check'
        '#   droptrace restart'
        ''
        '# ---- What to test ------------------------------------------------'
        ''
        '# The internet address to ping: one IP (an IP, so a DNS fault can''t look like a dropout).'
        'TARGET="8.8.8.8"'
        ''
        '# Seconds between pings, 0.5 to 60.'
        'PING_EVERY="2"'
        ''
        '# Seconds to wait for each reply. No more than PING_EVERY.'
        'PING_TIMEOUT="1"'
        ''
        '# Network interface to test from, e.g. eth0 (Linux) or en0 (macOS). Empty uses'
        '# the default route. Windows always uses the default route.'
        'INTERFACE=""'
        ''
        '# ---- Traceroute --------------------------------------------------'
        ''
        '# Seconds between scheduled traceroutes. One also runs at every dropout and recovery.'
        'TRACE_EVERY="300"'
        ''
        '# Maximum hops per traceroute.'
        'TRACE_MAX_HOPS="20"'
        ''
        '# Linux and macOS: traceroute probe type, udp, icmp or tcp. If most hops show "*"'
        '# even when the connection is fine, try icmp. Windows always uses icmp.'
        'TRACE_PROTOCOL="udp"'
        ''
        '# ---- Logs and cleanup --------------------------------------------'
        ''
        '# Where the logs go. Empty uses the standard place for this system:'
        '#   Linux:   /var/log/droptrace           (run as a user: ~/.local/state/droptrace)'
        '#   Windows: C:\ProgramData\DropTrace\logs   (run as a user: %LOCALAPPDATA%\DropTrace\logs)'
        '#   macOS:   /Library/Logs/DropTrace       (run as a user: ~/Library/Logs/DropTrace)'
        'LOG_DIR=""'
        ''
        '# Delete days older than this. 0 keeps logs forever (the limits below still apply).'
        'KEEP_DAYS="90"'
        ''
        '# Most space the logs may use, e.g. "1G". Oldest days go first. 0 means no limit.'
        'MAX_LOG_SIZE="0"'
        ''
        '# Delete the oldest days when the disk''s free space drops below this. A % of the'
        '# disk ("10%") or a size ("500M", "2G"). 0 turns this off. Today is never deleted.'
        'DISK_MIN_FREE="10%"'
    ) -join "`r`n"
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
        Read-Config (Get-ConfigPath)
        $given['TARGET']    = Read-Answer 'Address to ping (an IP)' $S.TARGET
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
                if ($given.Contains($k) -and $given[$k]) { $argList += (' -{0} "{1}"' -f $p, $given[$k]) }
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
    $dir = if ($scope -eq 'System') { $SysDir } else { $UsrDir }
    if (-not $dir) { Fail 'no folder for per-user files (LOCALAPPDATA is not set)' }
    $engine = Join-Path $dir $EngineName
    $conf = Join-Path $dir $ConfName

    Say "Installing droptrace $DtVersion to $dir"
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    if ($PSCommandPath -and ((Resolve-Path -LiteralPath $PSCommandPath).Path -ne $engine)) {
        Copy-Item -LiteralPath $PSCommandPath -Destination $engine -Force
    }
    Unblock-File -LiteralPath $engine -ErrorAction SilentlyContinue
    $shim = "@echo off`r`n`"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe`" -NoProfile -ExecutionPolicy Bypass -File `"%~dp0$EngineName`" %*`r`n"
    [IO.File]::WriteAllText((Join-Path $dir 'droptrace.cmd'), $shim, (New-Object System.Text.ASCIIEncoding))
    Set-PathEntry $scope $dir $true

    if (Test-Path -LiteralPath $conf) { Say "Keeping your existing config at $conf" }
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
    Write-Output "    The 'droptrace' command works in new terminal windows. In this one, use: & '$($dir)\droptrace.cmd' status"
}

# --- on / off -----------------------------------------------------------------------------------
function Stop-NtRunning([string] $Scope) {
    $t = Get-NtTask $Scope
    if ($t) { Stop-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName -ErrorAction SilentlyContinue }
    $dir = if ($Scope -eq 'System') { $SysDir } else { $UsrDir }
    $running = Get-RunningPid (Join-Path $dir 'logs')
    if ($running -and $running -ne $PID) { Stop-Process -Id $running -Force -ErrorAction SilentlyContinue }
}

function Enable-NtTask([string] $Scope) {
    # Stop a running copy first, so after an update the new version is the one that runs
    Stop-NtRunning $Scope
    $t = Get-NtTask $Scope
    Enable-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName | Out-Null
    Start-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName
    $logs = if ($Scope -eq 'System') { Join-Path $SysDir 'logs' } else { Join-Path $UsrDir 'logs' }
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
    Stop-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName -ErrorAction SilentlyContinue
    Disable-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName | Out-Null
    $dir = if ($Scope -eq 'System') { $SysDir } else { $UsrDir }
    $logs = Join-Path $dir 'logs'
    $running = Get-RunningPid $logs
    if ($running) { Stop-Process -Id $running -Force -ErrorAction SilentlyContinue }
    if (Test-Path -LiteralPath $logs) {
        $S.LOG_DIR = $logs
        Write-Log ("[{0}] Logging stopped (turned off)" -f (Get-Stamp))
        Remove-Item -LiteralPath (Get-PidFile $logs) -Force -ErrorAction SilentlyContinue
    }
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
        Read-LogLines $f.FullName | Where-Object { $_ -match 'DROPOUT|RESTORED|SUMMARY .*lost [1-9]|ERROR' }
    }
    if ($hits) { $hits | ForEach-Object { Write-Output $_ } } else { Write-Output '(none - no dropouts or packet loss logged)' }

    $dest = $Out
    if (-not $dest) {
        $dest = Join-Path $env:TEMP ('droptrace-logs-{0}-{1}.zip' -f $env:COMPUTERNAME, (Get-Date).ToString('yyyyMMdd-HHmmss', $Inv))
    }
    if ($dest -notlike '*.zip') { $dest += '.zip' }
    # Copy first, so files the logger is writing to can still be zipped
    $staging = Join-Path $env:TEMP ('droptrace-collect-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $staging -Force | Out-Null
    try {
        foreach ($f in $files) { Copy-Item -LiteralPath $f.FullName -Destination $staging }
        Compress-Archive -Path (Join-Path $staging '*') -DestinationPath $dest -Force
    } finally { Remove-Item -LiteralPath $staging -Recurse -Force -ErrorAction SilentlyContinue }
    Write-Output ''
    Write-Output "Logs saved to: $dest"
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
        $dir = if ($scope -eq 'System') { $SysDir } else { $UsrDir }
        $t = Get-NtTask $scope
        if ($t) {
            Say "Removing the $(if ($scope -eq 'System') { 'SYSTEM' } else { 'start-at-logon' }) scheduled task"
            Stop-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName -ErrorAction SilentlyContinue
            Unregister-ScheduledTask -TaskPath $t.TaskPath -TaskName $t.TaskName -Confirm:$false
        }
        $running = Get-RunningPid (Join-Path $dir 'logs')
        if ($running -and $running -ne $PID) { Stop-Process -Id $running -Force -ErrorAction SilentlyContinue }
        if (-not (Test-Path -LiteralPath $dir)) { continue }
        Set-PathEntry $scope $dir $false
        $conf = Join-Path $dir $ConfName
        $S.LOG_DIR = ''
        Read-Config $conf
        $logs = if ($S.LOG_DIR) { $S.LOG_DIR } else { Join-Path $dir 'logs' }
        Remove-Item -LiteralPath (Join-Path $dir $EngineName), (Join-Path $dir 'droptrace.cmd') -Force -ErrorAction SilentlyContinue
        if ($Purge) {
            if ((Split-Path $logs -Leaf) -match 'droptrace|^logs$') { Remove-Item -LiteralPath $logs -Recurse -Force -ErrorAction SilentlyContinue }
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
  install     Install or update. Asks questions when run with no options
                -Mode Service|StartAtLogon|OnDemand   -Yes (don't ask)   plus any setting below
  uninstall   Remove it (keeps your config and logs; add -Purge to delete them)
  cleanup     Compress and prune old logs now (also happens automatically)

Settings (for run, check and install; install saves them to the config):
  -Target IP   -PingEvery SECONDS   -PingTimeout SECONDS   -TraceEvery SECONDS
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
