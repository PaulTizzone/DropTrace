# Tests install.ps1's Test-SumsSignature with SHA256SUMS signed by openssl, as
# release.yml signs releases, with a throwaway test key
# (cmd/droptrace/testdata/release-sig), and its -Version choice (Select-Release,
# Test-NewerVersion) and the update question's answers. CI runs it under Windows PowerShell 5.1 and PowerShell 7;
# it exits 1 if any case fails.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$ast = [System.Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot 'install.ps1'), [ref]$null, [ref]$null)
foreach ($name in 'Test-SumsSignature', 'Select-Release', 'Test-NewerVersion', 'Read-UpdateAnswer') {
    $fn = $ast.Find({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq $name }, $true)
    if (-not $fn) { throw "install.ps1 has no $name function." }
    . ([scriptblock]::Create($fn.Extent.Text))
}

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

# -Version: GitHub's list as Invoke-RestMethod gives it (a draft is never listed
# to the installer, but is skipped all the same).
$releases = '[{"tag_name":"v0.5.0-beta","draft":false},{"tag_name":"v0.5.0-alpha.1","draft":false},{"tag_name":"v0.50.0","draft":false},{"tag_name":"v0.4.0-beta","draft":false},{"tag_name":"v0.6.0","draft":true}]' | ConvertFrom-Json
$picks = @(
    @{ Version = '0.4.0'; Want = 'v0.4.0-beta' },
    @{ Version = 'v0.4.0'; Want = 'v0.4.0-beta' },
    @{ Version = 'V0.4.0-anything'; Want = 'v0.4.0-beta' },
    @{ Version = '0.5.0-beta'; Want = 'v0.5.0-beta' },
    @{ Version = 'v0.5.0-alpha.1'; Want = 'v0.5.0-alpha.1' },
    @{ Version = '0.50.0'; Want = 'v0.50.0' },
    @{ Version = '0.5.0'; Want = 'more than one' },
    @{ Version = '0.6.0'; Want = 'no release' },
    @{ Version = '9.9.9'; Want = 'no release' },
    @{ Version = 'latest'; Want = "isn't a version" }
)
foreach ($c in $picks) {
    try { $got = (Select-Release -Releases $releases -Version $c.Version).tag_name } catch { $got = $_.Exception.Message }
    if ($got -notlike "*$($c.Want)*") { Write-Host "FAIL: -Version $($c.Version): got '$got', want '$($c.Want)'"; $bad++ } else { Write-Host "ok: -Version $($c.Version) -> $($c.Want)" }
}
$newer = @(
    @{ A = 'v0.5.0-beta'; B = 'v0.4.0-beta'; Want = $true },
    @{ A = 'v0.4.0-beta'; B = 'v0.5.0-beta'; Want = $false },
    @{ A = 'v0.5.0-beta'; B = 'v0.5.0-alpha'; Want = $false },
    @{ A = 'v0.10.0'; B = 'v0.9.9'; Want = $true },
    @{ A = 'v1.0.0'; B = 'v0.99.99'; Want = $true },
    @{ A = 'dev'; B = 'v0.4.0-beta'; Want = $false },
    @{ A = ''; B = 'v0.4.0-beta'; Want = $false }
)
foreach ($c in $newer) {
    $got = Test-NewerVersion $c.A $c.B
    if ($got -ne $c.Want) { Write-Host "FAIL: $($c.A) newer than $($c.B): got $got"; $bad++ } else { Write-Host "ok: $($c.A) newer than $($c.B): $got" }
}
foreach ($c in @(@{ In = ''; Want = 'on' }, @{ In = ' Y '; Want = 'on' }, @{ In = 'yes'; Want = 'on' }, @{ In = 'N'; Want = 'off' }, @{ In = 'no'; Want = 'off' }, @{ In = 'maybe'; Want = $null })) {
    $got = Read-UpdateAnswer $c.In
    if ($got -ne $c.Want) { Write-Host "FAIL: update answer '$($c.In)': got '$got'"; $bad++ } else { Write-Host "ok: update answer '$($c.In)' -> '$got'" }
}
Write-Host "PowerShell $($PSVersionTable.PSVersion)"
if ($bad) { exit 1 }
