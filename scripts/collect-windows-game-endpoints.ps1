# Read-only native Windows socket ownership sampling. No game launch, packet payloads,
# firewall changes, credential access or network connections initiated by this tool.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$ProcessId,
    [Parameter(Mandatory)][string]$ExpectedExecutable,
    [Parameter(Mandatory)][ValidateSet('Idle','HostLobby','BrowserRefresh','Join','Match','Leave')][string]$Phase,
    [Parameter(Mandatory)][string]$OutputPath,
    [ValidateRange(2,180)][int]$DurationSeconds = 15,
    [ValidateRange(250,5000)][int]$IntervalMilliseconds = 1000,
    [string[]]$PeerAddress = @()
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Windows is required.' }
$expected = (Resolve-Path -LiteralPath $ExpectedExecutable -ErrorAction Stop).ProviderPath
if (-not [IO.File]::Exists($expected)) { throw 'Expected executable is not a file.' }
$out = [IO.Path]::GetFullPath($OutputPath)
if ([IO.File]::Exists($out) -or [IO.Directory]::Exists($out)) { throw 'Output path already exists.' }
if (-not [IO.Directory]::Exists([IO.Path]::GetDirectoryName($out))) { throw 'Output directory must already exist.' }

function Get-VerifiedProcess {
    param([long]$ExpectedStartTicks = 0)
    $proc = Get-Process -Id $ProcessId -ErrorAction Stop
    try {
        $actual = $proc.Path
        if ([string]::IsNullOrEmpty($actual) -or
            -not [string]::Equals([IO.Path]::GetFullPath($actual), $expected, [StringComparison]::OrdinalIgnoreCase)) {
            throw 'PID executable does not match the expected executable.'
        }
        $ticks = $proc.StartTime.ToUniversalTime().Ticks
        if ($ExpectedStartTicks -ne 0 -and $ticks -ne $ExpectedStartTicks) {
            throw 'PID was reused or process restarted.'
        }
        return $ticks
    } finally { $proc.Dispose() }
}

$peerSet = [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
foreach ($addr in $PeerAddress) {
    $ip = [Net.IPAddress]::Parse($addr)
    if ($ip.IsIPv4MappedToIPv6) { $ip = $ip.MapToIPv4() }
    [void]$peerSet.Add($ip.ToString())
}
function Get-RemoteClass {
    param([string]$Address)
    $ip = [Net.IPAddress]::Parse($Address)
    if ($ip.IsIPv4MappedToIPv6) { $ip = $ip.MapToIPv4() }
    if ($peerSet.Contains($ip.ToString())) { return 'specified-peer' }
    if ([Net.IPAddress]::IsLoopback($ip)) { return 'loopback' }
    if ($ip.Equals([Net.IPAddress]::Any) -or $ip.Equals([Net.IPAddress]::IPv6Any)) { return 'unspecified' }
    return 'other-redacted'
}

$startTicks = Get-VerifiedProcess
$sha256 = (Get-FileHash -LiteralPath $expected -Algorithm SHA256).Hash.ToLowerInvariant()
$fileVersion = [Diagnostics.FileVersionInfo]::GetVersionInfo($expected).FileVersion
$namespace = 'root/StandardCimv2'
$filter = "OwningProcess = $ProcessId"
$samples = [Collections.Generic.List[object]]::new()
$clock = [Diagnostics.Stopwatch]::StartNew()
$startedUtc = [DateTime]::UtcNow.ToString('o')
# Always take at least one real sample, and abort on CIM or identity failure.
do {
    $null = Get-VerifiedProcess -ExpectedStartTicks $startTicks
    $sampleStart = $clock.ElapsedMilliseconds
    $udp = @(Get-CimInstance -Namespace $namespace -ClassName MSFT_NetUDPEndpoint -Filter $filter -ErrorAction Stop |
        ForEach-Object {
            if ([int]$_.OwningProcess -ne $ProcessId) { throw 'Unexpected UDP owner.' }
            [ordered]@{ localAddress = [string]$_.LocalAddress; localPort = [int]$_.LocalPort }
        } | Sort-Object -Property @{Expression={$_.localAddress}}, @{Expression={$_.localPort}})
    $tcp = @(Get-CimInstance -Namespace $namespace -ClassName MSFT_NetTCPConnection -Filter $filter -ErrorAction Stop |
        ForEach-Object {
            if ([int]$_.OwningProcess -ne $ProcessId) { throw 'Unexpected TCP owner.' }
            [ordered]@{
                localAddress = [string]$_.LocalAddress; localPort = [int]$_.LocalPort
                remoteClass = Get-RemoteClass -Address ([string]$_.RemoteAddress)
                remotePort = [int]$_.RemotePort; state = [string]$_.State
            }
        } | Sort-Object -Property @{Expression={$_.localAddress}}, @{Expression={$_.localPort}}, @{Expression={$_.remotePort}})
    $null = Get-VerifiedProcess -ExpectedStartTicks $startTicks
    $samples.Add([ordered]@{
        startedMs = $sampleStart
        finishedMs = $clock.ElapsedMilliseconds
        udp = $udp
        tcp = $tcp
    })
    if ($clock.Elapsed.TotalSeconds -ge $DurationSeconds) { break }
    $remaining = [math]::Max(1, ($DurationSeconds * 1000) - $clock.ElapsedMilliseconds)
    Start-Sleep -Milliseconds ([int][math]::Min($IntervalMilliseconds, $remaining))
} while ($clock.Elapsed.TotalSeconds -lt $DurationSeconds)
$null = Get-VerifiedProcess -ExpectedStartTicks $startTicks
if ((Get-FileHash -LiteralPath $expected -Algorithm SHA256).Hash.ToLowerInvariant() -ne $sha256) {
    throw 'Executable file hash changed during sampling.'
}
$report = [ordered]@{
    schema = 'battle-ex.windows-game-endpoints.v1'
    phase = $Phase
    startedUtc = $startedUtc
    elapsedMs = $clock.ElapsedMilliseconds
    intervalRequestedMs = $IntervalMilliseconds
    pid = $ProcessId
    processStartedUtc = [DateTime]::new($startTicks, [DateTimeKind]::Utc).ToString('o')
    executableName = [IO.Path]::GetFileName($expected)
    executableSha256 = $sha256
    fileVersion = $fileVersion
    sampleCount = $samples.Count
    samples = @($samples.ToArray())
    limitations = @('Only process-owned socket table snapshots; short-lived sockets can be missed.',
        'UDP destination, broadcast and multicast traffic are not established by a bind.',
        'No packet payloads or remote IP addresses are recorded.',
        'Sample completion does not establish game launch, room discovery, join or gameplay.')
}
$json = $report | ConvertTo-Json -Depth 9
# CreateNew prevents overwriting previous acceptance evidence, including races.
$stream = [IO.File]::Open($out, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
try {
    $bytes = [Text.UTF8Encoding]::new($false).GetBytes($json)
    $stream.Write($bytes, 0, $bytes.Length)
} finally { $stream.Dispose() }
Write-Output "Captured $($samples.Count) owned-socket snapshots for phase $Phase; no compatibility verdict."
