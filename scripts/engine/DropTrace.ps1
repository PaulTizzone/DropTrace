<#
.SYNOPSIS
  droptrace - log internet dropouts, with traceroutes captured as they happen.
  Engine for Windows. Works with the Windows PowerShell 5.1 built into Windows 10/11
  and Server 2016+, and with PowerShell 7.

.DESCRIPTION
  Pings a target once a second and writes, into one log file per day:
    - a SUMMARY line each minute (sent, replies, lost, loss %, min/avg/max latency)
    - every missed ping and ping error, on its own timestamped line
    - DROPOUT / RESTORED markers, with how long each dropout lasted
    - a traceroute every TRACE_EVERY seconds, plus one at each dropout and recovery

  Commands: run, on, off, status, check, collect, install, uninstall, cleanup, help.
  Run "droptrace help" (or this script with "help") for details.

  Project page: https://github.com/PaulTizzone/droptrace
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0)] [string] $Command = 'help',
    [string] $Mode,
    [Alias('Target')] [string] $Targets,
    [string] $Interface,
    [string] $TraceEvery,
    [string] $TraceMaxHops,
    [string] $TraceProtocol,
    [string] $DropAfter,
    [string] $KeepDays,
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
# The settings the scripts use. droptrace.conf has more (shared with the programs,
# which do more); the scripts skip those, without complaint.
$S = [ordered]@{
    TARGETS        = '8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9'
    INTERFACE      = ''
    TRACE_EVERY    = '300'
    TRACE_MAX_HOPS = '20'
    TRACE_PROTOCOL = 'udp'
    DROP_AFTER     = '2'
    LOG_DIR        = ''
    KEEP_DAYS      = '90'
}
$ParamMap = [ordered]@{
    Targets = 'TARGETS'; Interface = 'INTERFACE'; TraceEvery = 'TRACE_EVERY'; TraceMaxHops = 'TRACE_MAX_HOPS'
    TraceProtocol = 'TRACE_PROTOCOL'; DropAfter = 'DROP_AFTER'; LogDir = 'LOG_DIR'; KeepDays = 'KEEP_DAYS'
}

function Fail([string] $Message) { throw (New-Object System.InvalidOperationException($Message)) }
function Say([string] $Message) { Write-Output "==> $Message" }

function Get-ConfigPath {
    if ($env:DT_CONFIG) { return $env:DT_CONFIG }
    $sys = Join-Path $SysDir 'droptrace.conf'
    if ($IsAdmin -or -not $UsrDir) { return $sys }
    $usr = Join-Path $UsrDir 'droptrace.conf'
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

# The address the scripts ping: the first one in TARGETS ("8.8.8.8 Google, 1.1.1.1 ...").
$PingTarget = ''
function Set-PingTarget {
    $first = ($S.TARGETS -split ',')[0].Trim()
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

function Test-Settings {
    foreach ($k in 'TRACE_EVERY', 'TRACE_MAX_HOPS', 'DROP_AFTER') {
        if ($S[$k] -notmatch '^[1-9][0-9]*$') { Fail "$k must be a whole number above 0 (it's '$($S[$k])')" }
    }
    if ($S.KEEP_DAYS -notmatch '^(0|[1-9][0-9]*)$') { Fail "KEEP_DAYS must be a whole number, or 0 to keep logs forever (it's '$($S.KEEP_DAYS)')" }
    Set-PingTarget
    if ($script:PingTarget -notmatch '^[0-9A-Fa-f][0-9A-Fa-f.:]*$') { Fail "TARGETS must start with an IP address (it's '$($S.TARGETS)')" }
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
function Get-DayName([datetime] $When) { 'droptrace-' + $When.ToString('yyyy-MM-dd', $Inv) + '.log' }

$script:Echo = $false
function Write-Log([string] $Text, [datetime] $FileDate = (Get-Date)) {
    $file = Join-Path $S.LOG_DIR (Get-DayName $FileDate)
    for ($i = 0; $i -lt 10; $i++) {
        try { [IO.File]::AppendAllText($file, $Text + "`r`n", $Utf8); break }
        catch { Start-Sleep -Milliseconds 50 }   # another process briefly has the file open
    }
    if ($script:Echo) { Write-Host $Text }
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

# --- Log cleanup: gzip previous days, delete days older than KEEP_DAYS ---------------------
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

function Invoke-Cleanup([string] $Dir) {
    if (-not (Test-Path -LiteralPath $Dir)) { return }
    $today  = (Get-Date).ToString('yyyy-MM-dd', $Inv)
    $cutoff = (Get-Date).AddDays( - [int]$S.KEEP_DAYS).ToString('yyyy-MM-dd', $Inv)
    foreach ($f in Get-ChildItem -LiteralPath $Dir -File) {
        $m = [regex]::Match($f.Name, '^droptrace-(\d{4}-\d{2}-\d{2})\.(.*)$')
        if (-not $m.Success) { continue }
        $day = $m.Groups[1].Value; $rest = $m.Groups[2].Value
        try {
            if ($S.KEEP_DAYS -ne '0' -and $day -lt $cutoff) { Remove-Item -LiteralPath $f.FullName -Force }
            elseif ($rest -eq 'log' -and $day -ne $today) { Compress-LogFile $f.FullName }
        } catch { }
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
function Start-Trace([string] $Label) {
    if ($script:Traces.Count -ge 5) { return }   # never pile up
    $ps = [PowerShell]::Create()
    [void]$ps.AddScript($TraceScript.ToString()).AddArgument($script:PingTarget).AddArgument([int]$S.TRACE_MAX_HOPS)
    $item = New-Object PSObject -Property @{ PS = $ps; Handle = $ps.BeginInvoke(); Label = $Label; Start = (Get-Stamp) }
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
    Write-Log ("[{0}] Logging started (droptrace {1}) - target {2}, summary every minute, traceroute every {3}s, dropout after {4} missed pings{5}" -f `
        (Get-Stamp), $DtVersion, $script:PingTarget, $S.TRACE_EVERY, $S.DROP_AFTER, $noteText)
    if ($script:Echo) { Write-Host "    Logging to $($S.LOG_DIR) - press Ctrl+C to stop" }
    Invoke-Cleanup $S.LOG_DIR

    $pinger = New-Object System.Net.NetworkInformation.Ping
    $traceEvery = [int]$S.TRACE_EVERY; $dropAfter = [int]$S.DROP_AFTER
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
                    $reply = $pinger.Send($script:PingTarget, 1000)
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
                        Start-Trace 'recovered'
                    }
                } else {
                    if ($result -eq 'miss') { Write-Log ("[{0}] MISSED (no reply within 1s)" -f (Get-Stamp)) }
                    else { Write-Log ("[{0}] ERROR {1}" -f (Get-Stamp), $msg) }
                    $lost++; $misses++
                    if ($misses -eq 1) { $firstMiss = $now }
                    if (-not $down -and $misses -ge $dropAfter) {
                        $down = $true
                        Write-Log ("[{0}] *** DROPOUT DETECTED *** (first missed ping at {1})" -f (Get-Stamp), $firstMiss.ToString('HH:mm:ss', $Inv))
                        Start-Trace 'dropout'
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

                # A new day: compress yesterday and prune old logs
                if ($now.Date -ne $day) { $day = $now.Date; Invoke-Cleanup $S.LOG_DIR }

                if ($result -eq 'reply') {
                    $wait = 1000 - [int]$watch.ElapsedMilliseconds
                    if ($wait -gt 0) { Start-Sleep -Milliseconds $wait }
                }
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
    Write-Output "  target:      $($script:PingTarget)   (the scripts ping the first of TARGETS)"
    Write-Output "  traceroute:  every $($S.TRACE_EVERY)s, icmp, max $($S.TRACE_MAX_HOPS) hops"
    Write-Output "  dropout:     after $($S.DROP_AFTER) missed pings in a row"
    if ($S.KEEP_DAYS -eq '0') { Write-Output "  logs:        $($S.LOG_DIR) (kept forever)" }
    else { Write-Output "  logs:        $($S.LOG_DIR) (kept $($S.KEEP_DAYS) days)" }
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
        '# DropTrace configuration'
        '#'
        '# One setting per line, as KEY="value". This file is read as data, never run.'
        '# Every edition of DropTrace reads this same file: the scripts, the CLI, the'
        '# server (web page and Docker) and the desktop app, on Linux, Windows and macOS.'
        '# Settings an edition has no use for are skipped there, never an error.'
        '#'
        '# Every setting can also be set with an environment variable named DT_<KEY>,'
        '# e.g. DT_TARGETS="1.1.1.1 Cloudflare". Environment variables win over this file.'
        '#'
        '# After editing by hand, check it and restart the service (as root/administrator):'
        '#   droptrace check'
        '#   droptrace restart'
        ''
        '# ---- What to test ------------------------------------------------'
        ''
        '# Internet targets to ping, comma-separated, each an IP with an optional label.'
        '# An internet dropout is only declared when ALL of them stop answering at once.'
        '# Use IPs rather than hostnames, so a DNS fault can''t look like a dropout.'
        'TARGETS="8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9"'
        ''
        '# IPv6 testing: auto (test IPv6 if this machine has a public IPv6 address), on, or off.'
        'IPV6="auto"'
        ''
        '# IPv6 targets, used when IPv6 testing is on. An IPv6 dropout needs ALL of them to fail.'
        'TARGETS6="2001:4860:4860::8888 Google, 2606:4700:4700::1111 Cloudflare"'
        ''
        '# Your router: auto (detect the default gateway), an IP address, or off.'
        '# Pinging it is how a LAN fault is told apart from an internet fault.'
        'GATEWAY="auto"'
        ''
        '# How many hops along the route to ping every second, found automatically by'
        '# traceroute (hop 1 is usually your router). 0 turns hop monitoring off.'
        'HOP_COUNT="3"'
        ''
        '# Network interface to test from: e.g. eth0 (Linux), en0 (macOS), or the adapter''s'
        '# name in Network Connections, like Ethernet or Wi-Fi (Windows). Empty uses the'
        '# default route.'
        'INTERFACE=""'
        ''
        '# Missed pings in a row before a dropout (or a single target) is declared down.'
        'DROP_AFTER="2"'
        ''
        '# ---- Traceroute --------------------------------------------------'
        ''
        '# Seconds between scheduled traceroutes. One also runs at the start and end of'
        '# every dropout. Scheduled ones also refresh the list of hops being pinged.'
        'TRACE_EVERY="300"'
        ''
        '# Maximum hops per traceroute.'
        'TRACE_MAX_HOPS="20"'
        ''
        '# Scripts only: traceroute probe type, udp, icmp or tcp. If most hops show "*"'
        '# even when the connection is fine, try icmp. The programs always use icmp.'
        'TRACE_PROTOCOL="udp"'
        ''
        '# ---- DNS and TCP checks ------------------------------------------'
        ''
        '# Names to look up. A DNS outage is only declared when ALL lookups fail.'
        'DNS_CHECK_NAMES="google.com, cloudflare.com"'
        ''
        '# DNS servers to ask. "system" means this machine''s own DNS servers (on Windows,'
        '# asked directly so the DNS cache can''t hide an outage). Asking public servers'
        '# too shows whether only your usual DNS is at fault.'
        'DNS_SERVERS="system, 1.1.1.1, 8.8.8.8"'
        ''
        '# Seconds between DNS checks. 0 turns them off.'
        'DNS_EVERY="30"'
        ''
        '# host:port pairs to open a TCP connection to. These show whether real traffic'
        '# works when pings don''t (some networks deprioritise pings).'
        'TCP_CHECKS="1.1.1.1:443, 8.8.8.8:443"'
        ''
        '# Seconds between TCP checks. 0 turns them off.'
        'TCP_EVERY="30"'
        ''
        '# ---- Public IP ---------------------------------------------------'
        ''
        '# on or off. Asks an outside service for your public IP. A change usually means'
        '# your connection re-authenticated, which is a line drop even if pings barely blipped.'
        'PUBLIC_IP_CHECK="on"'
        ''
        '# Services to ask, tried in order. Each must return just the IP as plain text.'
        'PUBLIC_IP_URLS="https://api.ipify.org, https://icanhazip.com"'
        ''
        '# Seconds between public IP checks.'
        'PUBLIC_IP_EVERY="300"'
        ''
        '# ---- Degraded connection -----------------------------------------'
        ''
        '# Packet loss % in a minute that counts as degraded. 0 turns this check off.'
        'DEGRADED_LOSS="2"'
        ''
        '# Average latency (ms) in a minute that counts as degraded. 0 turns this check off.'
        'DEGRADED_LATENCY="150"'
        ''
        '# Jitter (ms) in a minute that counts as degraded. 0 turns this check off.'
        'DEGRADED_JITTER="50"'
        ''
        '# ---- Web page (server edition) -----------------------------------'
        ''
        '# Port for the report page. 0 turns the web page off.'
        'WEB_PORT="80"'
        ''
        '# Address to listen on. 0.0.0.0 is every address; set one IP to limit it.'
        '# There is no login: keep this on a trusted network, never expose it to the internet.'
        'WEB_BIND="0.0.0.0"'
        ''
        '# on or off. Serves Prometheus metrics at http://<server>:<WEB_PORT>/metrics.'
        'METRICS="off"'
        ''
        '# ---- Alerts ------------------------------------------------------'
        ''
        '# Where to send alerts. Empty turns alerts off. Works with Discord, Slack, ntfy,'
        '# Gotify, or any service that accepts a JSON POST.'
        'WEBHOOK_URL=""'
        ''
        '# auto (worked out from the URL), discord, slack, ntfy, gotify or json.'
        'WEBHOOK_FORMAT="auto"'
        ''
        '# Which events to alert on: dropout, degraded, target, ipv6, dns, tcp, public_ip,'
        '# route, monitor, cleanup, adapter. "all" for everything.'
        'WEBHOOK_EVENTS="dropout, ipv6, dns, public_ip"'
        ''
        '# ---- Logs and cleanup --------------------------------------------'
        ''
        '# Where logs and report data go. Empty uses the standard place for this system:'
        '#   Linux:   /var/log/droptrace           (scripts run as a user: ~/.local/state/droptrace)'
        '#   Windows: C:\ProgramData\DropTrace\logs   (scripts run as a user: %LOCALAPPDATA%\DropTrace\logs)'
        '#   macOS:   /Library/Logs/DropTrace       (scripts run as a user: ~/Library/Logs/DropTrace)'
        '#   Docker:  /data'
        '# Leave it empty if this file is shared between systems. %VARIABLES% work on Windows.'
        'LOG_DIR=""'
        ''
        '# Delete days older than this. 0 keeps logs forever (disk space still applies).'
        'KEEP_DAYS="90"'
        ''
        '# Delete the oldest days when the disk''s free space drops below this. A % of the'
        '# disk ("10%") or a size ("500M", "2G"). 0 turns this off. Today is never deleted.'
        'DISK_MIN_FREE="10%"'
        ''
        '# Most space the logs may use, e.g. "1G". Oldest days go first. 0 means no limit.'
        'MAX_LOG_SIZE="0"'
        ''
        '# Time zone for timestamps, e.g. Australia/Sydney. Empty uses the system''s.'
        'TIMEZONE=""'
        ''
        '# ---- Updates -----------------------------------------------------'
        ''
        '# GUI edition only: on or off. When on, the desktop app checks GitHub once a day'
        '# for a new release and offers to install it. The service never goes online for this.'
        'UPDATE_CHECK="off"'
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
        Fail "the DropTrace program is installed on this PC (the 'droptrace' service). It does the same job and more, using the same config and log folder. Use it, or uninstall it before using the scripts."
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
        $given['TARGETS']   = Read-Answer 'Addresses to ping (IPs, comma-separated; the scripts use the first)' $S.TARGETS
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
    $conf = Join-Path $dir 'droptrace.conf'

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
    foreach ($k in @($S.Keys)) { $S[$k] = '' }
    $S.TARGETS = '8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9'; $S.TRACE_EVERY = '300'; $S.TRACE_MAX_HOPS = '20'; $S.TRACE_PROTOCOL = 'udp'; $S.DROP_AFTER = '2'; $S.KEEP_DAYS = '90'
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
        $conf = Join-Path $dir 'droptrace.conf'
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
  -Targets "IP [label], ..."   -TraceEvery SECONDS   -TraceMaxHops N   -DropAfter N
  -KeepDays N    -LogDir PATH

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
