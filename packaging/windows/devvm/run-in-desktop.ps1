<#
.SYNOPSIS
  The DropTraceDesktop scheduled task's action on the Windows development VM
  (issue #57): runs C:\dev\desktop\job.ps1 in the signed-in desktop, writes
  its output to job.log and its exit code to job.done. desktop.ps1 writes the
  job and starts the task. Not for test machines or installed systems.
#>
$ErrorActionPreference = 'Continue'
$dir = 'C:\dev\desktop'
$log = Join-Path $dir 'job.log'
$code = 1
try {
    & (Join-Path $dir 'job.ps1') *>&1 | Out-File $log -Encoding utf8
    $code = if ($?) { 0 } else { 1 }
    if ($LASTEXITCODE) { $code = $LASTEXITCODE }
} catch {
    $_ | Out-String | Out-File $log -Append -Encoding utf8
}
Set-Content (Join-Path $dir 'job.done') $code -Encoding ascii
