# Build the upstream headless client and dedicated server for the disposable
# G3 fixture. No game binaries/assets are added to Battle EX or its releases.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_OS -ne 'Windows' -or $env:BATTLE_DUAL_MODE -notin @('game','game-ice')) {
    throw 'This build is restricted to the disposable Windows game CI.'
}
$commit = '5d682733e482950f686663c129adc4b751c8d790'
$root = Join-Path $env:RUNNER_TEMP 'battle-ex-ci-teeworlds'
$src = Join-Path $root 'source'
$build = Join-Path $root 'build'
if (Test-Path $root) { throw 'Game fixture path already exists' }
New-Item -ItemType Directory -Path $src -Force | Out-Null
function Invoke-Checked {
    param([string]$Exe, [string[]]$Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Exe failed ($LASTEXITCODE)" }
}
Invoke-Checked 'git' @('-C',$src,'init','--quiet')
Invoke-Checked 'git' @('-C',$src,'remote','add','origin','https://github.com/teeworlds/teeworlds.git')
Invoke-Checked 'git' @('-C',$src,'fetch','--depth','1','origin',$commit)
Invoke-Checked 'git' @('-C',$src,'checkout','--detach','FETCH_HEAD')
if ((git -C $src rev-parse HEAD).Trim() -ne $commit) { throw 'Unexpected Teeworlds commit' }
Invoke-Checked 'git' @('-C',$src,'submodule','update','--init','--depth','1')
if ((git -C $src/datasrc/maps rev-parse HEAD).Trim() -ne '1d3401a37a3334e311faf18a22aeff0e0ac9ee65') {
    throw 'Unexpected map submodule'
}
if ((git -C $src/datasrc/languages rev-parse HEAD).Trim() -ne '4ed69dd7497ca6e04bab0b042f137bf97f3c5d0a') {
    throw 'Unexpected language submodule'
}
# The pinned upstream Windows dependency script fetches its own pinned
# teeworlds-libs commit (SDL2 and FreeType); no unpinned package installer.
Invoke-Checked 'cmake' @('-S',$src,'-B',$build,'-A','x64','-DCMAKE_POLICY_VERSION_MINIMUM=3.5','-DHEADLESS_CLIENT=ON','-DCLIENT=ON','-DDEV=ON','-DDOWNLOAD_DEPENDENCIES=ON','-DDOWNLOAD_GTEST=OFF',"-DCMAKE_RUNTIME_OUTPUT_DIRECTORY_RELEASE=$build")
Invoke-Checked 'cmake' @('--build',$build,'--config','Release','--target','teeworlds_srv','teeworlds','--parallel','4')
foreach ($path in @('teeworlds_srv.exe','teeworlds.exe','data/maps/dm1.map','data/fonts/DejaVuSans.ttf')) {
    if (-not (Test-Path (Join-Path $build $path))) {
        throw "Missing upstream game fixture $path"
    }
}
if (-not (Get-ChildItem (Join-Path $build 'data/fonts') -File -ErrorAction SilentlyContinue)) { throw 'Missing upstream game fonts' }
"BATTLE_CI_GAME_DIR=$build" | Out-File -FilePath $env:GITHUB_ENV -Encoding utf8 -Append
"BATTLE_CI_GAME_COMMIT=$commit" | Out-File -FilePath $env:GITHUB_ENV -Encoding utf8 -Append
Write-Host "PASS: built upstream Teeworlds headless client and dedicated server at $commit"
