# Tests install.ps1's Test-SumsSignature with SHA256SUMS signed by openssl, as
# release.yml signs releases, with a throwaway test key
# (cmd/droptrace/testdata/release-sig). CI runs it under Windows PowerShell 5.1
# and PowerShell 7; it exits 1 if any case fails.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$ast = [System.Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot 'install.ps1'), [ref]$null, [ref]$null)
$fn = $ast.Find({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq 'Test-SumsSignature' }, $true)
if (-not $fn) { throw 'install.ps1 has no Test-SumsSignature function.' }
. ([scriptblock]::Create($fn.Extent.Text))

$data = Join-Path $root 'cmd\droptrace\testdata\release-sig'
$sums = [IO.File]::ReadAllBytes((Join-Path $data 'SHA256SUMS'))
$sig = [IO.File]::ReadAllBytes((Join-Path $data 'SHA256SUMS.sig'))
$key = [IO.File]::ReadAllText((Join-Path $data 'test-key.pem'))
$other = [IO.File]::ReadAllText((Join-Path $data 'other-key.pem'))
$release = [IO.File]::ReadAllText((Join-Path $root 'cmd\droptrace\release-key.pem'))
$changed = [byte[]]$sums.Clone(); $changed[0] = $changed[0] -bxor 1
$short = [byte[]]$sig[0..($sig.Length - 2)]
$long = [byte[]]($sig + [byte]0)

$cases = @(
    @{ Name = 'a good signature'; Sums = $sums; Sig = $sig; Key = $key; Want = $true },
    @{ Name = 'changed checksums'; Sums = $changed; Sig = $sig; Key = $key; Want = $false },
    @{ Name = 'another key'; Sums = $sums; Sig = $sig; Key = $other; Want = $false },
    @{ Name = 'the release key'; Sums = $sums; Sig = $sig; Key = $release; Want = $false },
    @{ Name = 'a signature a byte short'; Sums = $sums; Sig = $short; Key = $key; Want = $false },
    @{ Name = 'a signature a byte long'; Sums = $sums; Sig = $long; Key = $key; Want = $false },
    @{ Name = 'no signature'; Sums = $sums; Sig = [byte[]]@(); Key = $key; Want = $false }
)
$bad = 0
foreach ($c in $cases) {
    $got = Test-SumsSignature -Sums $c.Sums -Signature $c.Sig -KeyPem $c.Key
    if ($got -ne $c.Want) { Write-Host "FAIL: $($c.Name): got $got, want $($c.Want)"; $bad++ } else { Write-Host "ok: $($c.Name)" }
}
try {
    Test-SumsSignature -Sums $sums -Signature $sig -KeyPem "-----BEGIN PUBLIC KEY-----`nAAAA`n-----END PUBLIC KEY-----" | Out-Null
    Write-Host 'FAIL: a key that is not P-256 was used'; $bad++
} catch { Write-Host 'ok: a key that is not P-256 is refused' }
Write-Host "PowerShell $($PSVersionTable.PSVersion)"
if ($bad) { exit 1 }
