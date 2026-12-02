# One-shot secret delivery: only this Runner retains the RSA private key.
[CmdletBinding()]
param()
Set-StrictMode -Version Latest
$ErrorActionPreference='Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or
    $env:GITHUB_REPOSITORY -ne 'xzcode/ex-battle' -or
    $env:GITHUB_REF -ne 'refs/heads/test/meteor-907-preflight' -or
    $env:GITHUB_RUN_ID -notmatch '^\d+$' -or $env:GITHUB_RUN_ATTEMPT -notmatch '^\d+$') {
    throw 'Expected exact hosted Windows CI'
}
$private=Join-Path $env:RUNNER_TEMP 'meteor-private-handoff.pem'
$cipher=Join-Path $env:RUNNER_TEMP 'meteor-handoff.bin'
$plain=Join-Path $env:RUNNER_TEMP 'meteor-handoff-url.txt'
$openssl=Join-Path $env:ProgramFiles 'Git/usr/bin/openssl.exe'
try {
    $path='.ci/meteor-handoff/'+$env:GITHUB_RUN_ID+'-'+$env:GITHUB_RUN_ATTEMPT+'.json'
    $uri='https://api.github.com/repos/xzcode/ex-battle/contents/'+$path+'?ref=test%2Fmeteor-907-preflight'
    $headers=@{Authorization=('Bearer '+$env:GH_TOKEN);Accept='application/vnd.github+json';'X-GitHub-Api-Version'='2022-11-28';'Cache-Control'='no-cache'}
    $deadline=[DateTime]::UtcNow.AddMinutes(7)
    $envelope=$null
    while ([DateTime]::UtcNow -lt $deadline) {
        try {
            $file=Invoke-RestMethod -Uri $uri -Headers $headers -TimeoutSec 10
            if ($file.encoding -ne 'base64' -or $file.size -gt 4096) { throw 'Invalid handoff object' }
            $envelope=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($file.content)) | ConvertFrom-Json
            break
        } catch {
            Start-Sleep -Seconds 5
        }
    }
    if ($null -eq $envelope) { throw 'Private handoff not received' }
    if ($envelope.schema -ne 'ex-battle.meteor-private-handoff.v1' -or
        $envelope.runId -ne $env:GITHUB_RUN_ID -or $envelope.attempt -ne $env:GITHUB_RUN_ATTEMPT -or
        $envelope.headSha -ne $env:GITHUB_SHA -or
        $envelope.packageSha256 -ne 'b86278ee25f4ae108f63f7696801dac858ff87ceaab54e2a9384aba8544c9318') {
        throw 'Handoff identity mismatch'
    }
    $bytes=[Convert]::FromBase64String($envelope.ciphertext)
    if ($bytes.Length -ne 384) { throw 'Unexpected RSA ciphertext size' }
    [IO.File]::WriteAllBytes($cipher,$bytes)
    & $openssl pkeyutl -decrypt -inkey $private -in $cipher -pkeyopt rsa_padding_mode:oaep -pkeyopt rsa_oaep_md:sha256 -pkeyopt rsa_mgf1_md:sha256 -out $plain 2>$null
    if ($LASTEXITCODE -ne 0) { throw 'Handoff decryption failed' }
    $link=[IO.File]::ReadAllText($plain).Trim()
    $u=[Uri]$link
    if ($u.Scheme -ne 'https' -or $u.Host -notmatch '^usr-[a-z0-9]+\.gatewayusercontent\.com$' -or $u.UserInfo -or $u.Fragment -or -not $u.IsDefaultPort) { throw 'Invalid private fixture URI' }
    Remove-Item -LiteralPath $private,$cipher,$plain -Force
    # This is a process-only environment variable, never a workflow output.
    $env:BEX_PRIVATE_FIXTURE_URL=$link
    $link=$null
    Remove-Item Env:GH_TOKEN -ErrorAction SilentlyContinue
    python scripts/prepare-ci-meteor.py prepare
    if ($LASTEXITCODE -ne 0) { throw 'Verified fixture preparation failed' }
    Write-Host 'PASS: one-run private handoff and exact archive verification'
} finally {
    Remove-Item Env:BEX_PRIVATE_FIXTURE_URL -ErrorAction SilentlyContinue
    foreach ($p in @($private,$cipher,$plain)) {
        if (Test-Path -LiteralPath $p) {Remove-Item -LiteralPath $p -Force}
    }
}
