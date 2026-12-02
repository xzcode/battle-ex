# Targeted native x86 loader check for the exact inspected Meteor archive entries.
# No game files, network privileges, optional-feature installation, or game execution.
[CmdletBinding()]
param([Parameter(Mandatory=$true)][string]$OutputPath)
Set-StrictMode -Version Latest
$ErrorActionPreference='Stop'
if ([Environment]::Is64BitProcess -or $env:GITHUB_ACTIONS -ne 'true' -or
    $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or
    $env:GITHUB_REPOSITORY -ne 'xzcode/ex-battle' -or
    $env:GITHUB_REF -ne 'refs/heads/test/meteor-907-preflight') {
    throw 'Expected disposable hosted x86 Windows CI'
}
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class MeteorSystemLoader {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, ExactSpelling=true, SetLastError=true)]
    public static extern IntPtr LoadLibraryExW(string filename, IntPtr file, uint flags);
    [DllImport("kernel32.dll", ExactSpelling=true, SetLastError=true)]
    public static extern bool FreeLibrary(IntPtr module);
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, ExactSpelling=true, SetLastError=true)]
    public static extern uint GetModuleFileNameW(IntPtr module, StringBuilder name, uint length);
    [DllImport("kernel32.dll", CharSet=CharSet.Ansi, ExactSpelling=true, SetLastError=true)]
    public static extern IntPtr GetProcAddress(IntPtr module, string name);
    [DllImport("kernel32.dll", ExactSpelling=true)] public static extern uint GetACP();
    [DllImport("kernel32.dll", ExactSpelling=true)] public static extern ushort GetSystemDefaultLangID();
}
'@
# These are the direct system imports observed in the original PE tables.
# ddfix.dll and D3DX9_43.dll are app-local candidates and are NOT loaded here.
$common=@('kernel32.dll','user32.dll','d3d8.dll','winmm.dll','dinput.dll','dsound.dll',
          'avifil32.dll','gdi32.dll','advapi32.dll','ole32.dll','ws2_32.dll','snmpapi.dll')
$earlier=$common+@('ddraw.dll')
$enhanced=$common+@('dinput8.dll','d3d9.dll','psapi.dll','crypt32.dll','shell32.dll',
                    'imm32.dll','msvcrt.dll','msvcp60.dll','ntdll.dll')
# Named functions independently observed during static import inspection.
$exports=@{'d3d8.dll'=@('Direct3DCreate8');'d3d9.dll'=@('Direct3DCreate9');
           'dinput8.dll'=@('DirectInput8Create')}
$rows=@()
foreach($name in (@($earlier+$enhanced)|Sort-Object -Unique)) {
    # System32 search flag follows WOW64's system-only lookup. Do not add game directories.
    $m=[MeteorSystemLoader]::LoadLibraryExW($name,[IntPtr]::Zero,0x800)
    $code=[Runtime.InteropServices.Marshal]::GetLastWin32Error()
    $row=[ordered]@{name=$name; earlier=($name -in $earlier); enhanced=($name -in $enhanced);
        systemX86File=(Test-Path -LiteralPath (Join-Path (Join-Path $env:WINDIR 'SysWOW64') $name) -PathType Leaf);
        loaded=($m -ne [IntPtr]::Zero); win32Error=$null; resolvedSystemPath=$null;
        missingObservedExports=@()}
    if($m -eq [IntPtr]::Zero) {$row.win32Error=$code}
    else {
        try {
            $buffer=New-Object System.Text.StringBuilder 32768
            $n=[MeteorSystemLoader]::GetModuleFileNameW($m,$buffer,[uint32]$buffer.Capacity)
            if($n -gt 0 -and $n -lt $buffer.Capacity){
                $directory=[IO.Path]::GetDirectoryName($buffer.ToString())
                $row.resolvedSystemPath=($directory -ieq (Join-Path $env:WINDIR 'SysWOW64') -or
                                         $directory -ieq (Join-Path $env:WINDIR 'System32'))
            }
            if($exports.ContainsKey($name)){
                foreach($symbol in $exports[$name]){
                    if([MeteorSystemLoader]::GetProcAddress($m,$symbol) -eq [IntPtr]::Zero){
                        $row.missingObservedExports+=@($symbol)
                    }
                }
            }
        } finally {[void][MeteorSystemLoader]::FreeLibrary($m)}
    }
    $rows+=@([pscustomobject]$row)
}
$registry=[Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]::LocalMachine,[Microsoft.Win32.RegistryView]::Registry32)
try {
    $key=$registry.OpenSubKey('SOFTWARE\InterServ\Meteor')
    $keyPresent=$null -ne $key
    if($keyPresent){$key.Dispose()}
} finally {$registry.Dispose()}
$missingEarlier=@($rows|Where-Object {$_.earlier -and (-not $_.loaded -or $_.resolvedSystemPath -ne $true -or $_.missingObservedExports.Count -gt 0)}|ForEach-Object {$_.name})
$missingEnhanced=@($rows|Where-Object {$_.enhanced -and (-not $_.loaded -or $_.resolvedSystemPath -ne $true -or $_.missingObservedExports.Count -gt 0)}|ForEach-Object {$_.name})
$report=[ordered]@{
    schema='ex-battle.meteor-system-imports.v1'; architecture='x86';
    earlyExecutableSha256='289afb0aa44a47921d167fc24d6d404c60d6d00c299ac27d45fc61e16231b498';
    enhancedExecutableSha256='baebb6d59e6da61e03660c57c31f842f8a3ec157f07d1e2f9bf8d78373a58619';
    ansiCodePage=[MeteorSystemLoader]::GetACP(); systemLangId=[MeteorSystemLoader]::GetSystemDefaultLangID();
    interservRegistry32Present=$keyPresent; systemImports=$rows;
    earlierMissing=$missingEarlier; enhancedMissing=$missingEnhanced;
    applicationLocalLibrariesNotLoaded=@('ddfix.dll','D3DX9_43.dll');
    gameExecuted=$false; dependencyGatePassed=($missingEarlier.Count -eq 0 -and $missingEnhanced.Count -eq 0)
}
$report|ConvertTo-Json -Depth 6|Set-Content -LiteralPath $OutputPath -Encoding utf8
$report|ConvertTo-Json -Depth 6|Write-Output
# A missing system import is diagnostic evidence, not proof of the prior game's exit cause.
if(-not $report.dependencyGatePassed){exit 2}
