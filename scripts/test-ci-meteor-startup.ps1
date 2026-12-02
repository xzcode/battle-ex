# Isolated actual game startup (not a lobby/gameplay test).
# The downloaded installer is never executed. No Battle EX tokens are issued.
[CmdletBinding()]
param([ValidateSet('enhanced','earlier')][string]$Variant='enhanced')
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:GITHUB_REPOSITORY -ne 'xzcode/battle-ex' -or $env:GITHUB_REF -ne 'refs/heads/test/meteor-907-preflight') { throw 'Disposable hosted CI required.' }
$work = Join-Path $env:RUNNER_TEMP 'battle-ex-meteor-ci'
$game = if ($Variant -eq 'enhanced') { Join-Path $work 'unpacked/app/Meteor.exe' } else { Join-Path $work 'earlier/app/Meteor.exe' }
$expected = if ($Variant -eq 'enhanced') {'baebb6d59e6da61e03660c57c31f842f8a3ec157f07d1e2f9bf8d78373a58619'} else {'289afb0aa44a47921d167fc24d6d404c60d6d00c299ac27d45fc61e16231b498'}
$hash = (Get-FileHash -LiteralPath $game -Algorithm SHA256).Hash.ToLowerInvariant()
if ($hash -ne $expected) { throw 'Game hash changed.' }
$group = 'BattleEX Meteor Startup ' + $env:GITHUB_RUN_ID + ' ' + $env:BEX_METEOR_ROLE
$report = [ordered]@{ schema='battle-ex.meteor-startup.v2'; variant=$Variant; role=$env:BEX_METEOR_ROLE; executableSha256=$hash; installerExecuted=$false; networkIsolation=$false; restrictedLaunch=$false; defenderScan='unavailable'; aliveAfter15s=$false; windowVisible=$false; foregroundGameWindow=$false; privateScreenshot=$false; stage='preflight'; startupPassed=$false; exitCode=$null; exitStatusHex=$null; elapsedMs=$null; missingX86Imports=@(); importPresence=@(); interservRegistry32Present=$null; crashEvents=@(); diagnosticError=$null; processHandleRetained=$false; windowEverVisible=$false }
$proc = $null
$handle = $null
Add-Type -AssemblyName System.Drawing
Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;
public sealed class MeteorRestrictedProcess : IDisposable {
    [StructLayout(LayoutKind.Sequential,CharSet=CharSet.Unicode)]
    struct STARTUPINFO {
        public int cb; public string lpReserved, lpDesktop, lpTitle;
        public uint dwX,dwY,dwXSize,dwYSize,dwXCountChars,dwYCountChars,dwFillAttribute,dwFlags;
        public ushort wShowWindow,cbReserved2; public IntPtr lpReserved2,hStdInput,hStdOutput,hStdError;
    }
    [StructLayout(LayoutKind.Sequential)]
    struct PROCESS_INFORMATION { public IntPtr process,thread; public uint pid,tid; }
    [StructLayout(LayoutKind.Sequential)]
    struct SID_AND_ATTRIBUTES { public IntPtr sid; public uint attributes; }
    [StructLayout(LayoutKind.Sequential)]
    struct BASIC_LIMIT {
        public long PerProcessUserTimeLimit,PerJobUserTimeLimit;public uint LimitFlags;
        public UIntPtr MinimumWorkingSetSize,MaximumWorkingSetSize;
        public uint ActiveProcessLimit; public UIntPtr Affinity; public uint PriorityClass,SchedulingClass;
    }
    [StructLayout(LayoutKind.Sequential)]
    struct IO_COUNTERS { public ulong a,b,c,d,e,f; }
    [StructLayout(LayoutKind.Sequential)]
    struct EXTENDED_LIMIT {
        public BASIC_LIMIT BasicLimitInformation;public IO_COUNTERS IoInfo;
        public UIntPtr ProcessMemoryLimit,JobMemoryLimit,PeakProcessMemoryUsed,PeakJobMemoryUsed;
    }
    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left,Top,Right,Bottom; }
    [DllImport("kernel32.dll")] static extern IntPtr GetCurrentProcess();
    [DllImport("kernel32.dll",SetLastError=true)] static extern bool CloseHandle(IntPtr h);
    [DllImport("advapi32.dll",SetLastError=true)] static extern bool OpenProcessToken(IntPtr p,uint a,out IntPtr t);
    [DllImport("advapi32.dll",SetLastError=true)] static extern bool CreateRestrictedToken(IntPtr t,uint flags,uint dc,IntPtr ds,uint pc,IntPtr ps,uint rc,IntPtr rs,out IntPtr n);
    [DllImport("advapi32.dll",CharSet=CharSet.Unicode,SetLastError=true)] static extern bool ConvertStringSidToSidW(string s,out IntPtr sid);
    [DllImport("advapi32.dll")] static extern uint GetLengthSid(IntPtr sid);
    [DllImport("kernel32.dll")] static extern IntPtr LocalFree(IntPtr mem);
    [DllImport("advapi32.dll",SetLastError=true)] static extern bool SetTokenInformation(IntPtr t,int c,ref SID_AND_ATTRIBUTES data,uint len);
    [DllImport("advapi32.dll",SetLastError=true)] static extern bool GetTokenInformation(IntPtr t,int c,out uint data,uint len,out uint ret);
    [DllImport("advapi32.dll",CharSet=CharSet.Unicode,SetLastError=true)] static extern bool CreateProcessAsUserW(IntPtr t,string app,StringBuilder cmd,IntPtr pa,IntPtr ta,bool inherit,uint flags,IntPtr env,string cwd,ref STARTUPINFO si,out PROCESS_INFORMATION pi);
    [DllImport("kernel32.dll",CharSet=CharSet.Unicode,SetLastError=true)] static extern IntPtr CreateJobObjectW(IntPtr a,string n);
    [DllImport("kernel32.dll",SetLastError=true)] static extern bool SetInformationJobObject(IntPtr job,int info,ref EXTENDED_LIMIT lim,uint len);
    [DllImport("kernel32.dll",SetLastError=true)] static extern bool AssignProcessToJobObject(IntPtr job,IntPtr process);
    [DllImport("kernel32.dll",SetLastError=true)] static extern uint ResumeThread(IntPtr thread);
    [DllImport("kernel32.dll",SetLastError=true)] static extern bool TerminateProcess(IntPtr p,uint code);
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll",SetLastError=true)] public static extern uint GetWindowThreadProcessId(IntPtr hwnd,out uint pid);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr hwnd,out RECT rect);
    public uint Pid {get; private set;}
    IntPtr job, process;
    [DllImport("kernel32.dll",SetLastError=true)] static extern uint WaitForSingleObject(IntPtr handle,uint milliseconds);
    [DllImport("kernel32.dll",SetLastError=true)] static extern bool GetExitCodeProcess(IntPtr process,out uint code);
    public bool Exited { get { uint r=WaitForSingleObject(process,0); if(r==0)return true; if(r==258)return false; throw new Win32Exception(Marshal.GetLastWin32Error(),"WaitForSingleObject"); } }
    public uint ExitCode { get { if(!Exited)throw new InvalidOperationException("Process still active"); uint code; Check(GetExitCodeProcess(process,out code),"GetExitCodeProcess"); return code; } }
    static void Check(bool v,string step) { if(!v)throw new Win32Exception(Marshal.GetLastWin32Error(),step); }
    public static MeteorRestrictedProcess Start(string exe,string cwd,string[] environment) {
        IntPtr parent=IntPtr.Zero, token=IntPtr.Zero, sid=IntPtr.Zero, env=IntPtr.Zero;
        var pi=new PROCESS_INFORMATION();
        var result=new MeteorRestrictedProcess();
        try {
            Check(OpenProcessToken(GetCurrentProcess(),0x008F,out parent),"OpenProcessToken");
            Check(CreateRestrictedToken(parent,5,0,IntPtr.Zero,0,IntPtr.Zero,0,IntPtr.Zero,out token),"CreateRestrictedToken");
            Check(ConvertStringSidToSidW("S-1-16-8192",out sid),"medium integrity SID");
            var label=new SID_AND_ATTRIBUTES {sid=sid,attributes=0x20};
            Check(SetTokenInformation(token,25,ref label,(uint)Marshal.SizeOf(typeof(SID_AND_ATTRIBUTES))+GetLengthSid(sid)),"SetTokenInformation");
            uint elevated,ret;
            Check(GetTokenInformation(token,20,out elevated,4,out ret),"GetTokenInformation");
            if(elevated!=0)throw new InvalidOperationException("restricted token unexpectedly elevated");
            result.job=CreateJobObjectW(IntPtr.Zero,null);
            Check(result.job!=IntPtr.Zero,"CreateJobObject");
            var limit=new EXTENDED_LIMIT();
            limit.BasicLimitInformation.LimitFlags=0x2008;
            limit.BasicLimitInformation.ActiveProcessLimit=1;
            Check(SetInformationJobObject(result.job,9,ref limit,(uint)Marshal.SizeOf(typeof(EXTENDED_LIMIT))),"SetInformationJobObject");
            Array.Sort(environment,StringComparer.OrdinalIgnoreCase);
            env=Marshal.StringToHGlobalUni(String.Join("\0",environment)+"\0\0");
            var si=new STARTUPINFO {cb=Marshal.SizeOf(typeof(STARTUPINFO)),lpDesktop="winsta0\\default"};
            Check(CreateProcessAsUserW(token,exe,new StringBuilder("\""+exe+"\""),IntPtr.Zero,IntPtr.Zero,false,0x404,env,cwd,ref si,out pi),"CreateProcessAsUser");
            Check(AssignProcessToJobObject(result.job,pi.process),"AssignProcessToJobObject");
            Check(ResumeThread(pi.thread)!=0xFFFFFFFF,"ResumeThread");
            result.Pid=pi.pid;
            result.process=pi.process;pi.process=IntPtr.Zero;
            return result;
        } catch {
            if(pi.process!=IntPtr.Zero)TerminateProcess(pi.process,1);
            result.Dispose();throw;
        } finally {
            if(pi.thread!=IntPtr.Zero)CloseHandle(pi.thread);
            if(pi.process!=IntPtr.Zero)CloseHandle(pi.process);
            if(env!=IntPtr.Zero)Marshal.FreeHGlobal(env);
            if(sid!=IntPtr.Zero)LocalFree(sid);
            if(token!=IntPtr.Zero)CloseHandle(token);
            if(parent!=IntPtr.Zero)CloseHandle(parent);
        }
    }
    public void Dispose() { if(job!=IntPtr.Zero){CloseHandle(job);job=IntPtr.Zero;} if(process!=IntPtr.Zero){WaitForSingleObject(process,5000);CloseHandle(process);process=IntPtr.Zero;} }
}
'@
try {
    if (@(Get-NetFirewallProfile -PolicyStore ActiveStore | Where-Object Enabled -ne True).Count -ne 0) { throw 'Firewall profiles must be enabled.' }
    foreach ($dir in @('Inbound','Outbound')) {
        $name = "$group $dir"
        New-NetFirewallRule -Name $name -DisplayName $name -Group $group -Direction $dir -Action Block -Program $game -Profile Any -Enabled True -ErrorAction Stop | Out-Null
        $r = Get-NetFirewallRule -Name $name -PolicyStore ActiveStore
        if ($r.Action -ne 'Block' -or $r.Enabled -ne 'True' -or $r.Direction -ne $dir -or (Get-NetFirewallApplicationFilter -AssociatedNetFirewallRule $r).Program -ne $game) { throw 'Effective game firewall mismatch.' }
    }
    $report.networkIsolation=$true
    $report.stage='scan'
    if (Get-Command Get-MpComputerStatus -ErrorAction SilentlyContinue) {
        $mp=Get-MpComputerStatus -ErrorAction SilentlyContinue
        if ($null -ne $mp -and $mp.AntivirusEnabled) {
            Start-MpScan -ScanType CustomScan -ScanPath (Split-Path $game) -ErrorAction Stop
            $hits=@(Get-MpThreatDetection -ErrorAction SilentlyContinue | Where-Object { @($_.Resources | Where-Object { $_ -like "*$work*" }).Count -gt 0 })
            if ($hits.Count -gt 0) { $report.defenderScan='detection';throw 'Security scan reported a detection.' }
            $report.defenderScan='completed-no-reported-detection'
        }
    }
    $report.stage='dependency-inventory'
    $imports=@('KERNEL32.dll','USER32.dll','d3d8.dll','WINMM.dll','DINPUT.dll','DSOUND.dll','AVIFIL32.dll','GDI32.dll','ADVAPI32.dll','ole32.dll','WS2_32.dll','snmpapi.dll')
    if ($Variant -eq 'enhanced') {$imports+=@('ddfix.dll','DINPUT8.dll','d3d9.dll','d3dx9_43.dll','PSAPI.dll','CRYPT32.dll','SHELL32.dll','IMM32.dll','msvcrt.dll','msvcp60.dll','ntdll.dll')}else{$imports+=@('DDRAW.dll')}
    foreach ($dll in $imports) {
        $app=Test-Path -LiteralPath (Join-Path (Split-Path $game) $dll) -PathType Leaf
        $system=Test-Path -LiteralPath (Join-Path (Join-Path $env:WINDIR 'SysWOW64') $dll) -PathType Leaf
        $report.importPresence+=@{name=$dll; app=$app; systemX86=$system}
        if (-not ($app -or $system)) {$report.missingX86Imports+=@($dll)}
    }
    $key=[Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]::LocalMachine,[Microsoft.Win32.RegistryView]::Registry32)
    try {$sub=$key.OpenSubKey('SOFTWARE\InterServ\Meteor');$report.interservRegistry32Present=($null -ne $sub);if ($null -ne $sub) {$sub.Dispose()}}finally{$key.Dispose()}
    $report.stage='restricted-launch'
    $safeEnv = @()
    foreach($key in @('SystemRoot','WINDIR','SystemDrive','TEMP','TMP','USERPROFILE','APPDATA','LOCALAPPDATA','ProgramFiles','ProgramFiles(x86)','CommonProgramFiles','CommonProgramFiles(x86)','COMPUTERNAME','USERNAME','USERDOMAIN','HOMEDRIVE','HOMEPATH','PUBLIC','ProgramData','COMSPEC','PROCESSOR_ARCHITECTURE','NUMBER_OF_PROCESSORS','PATHEXT')) {
        $value = [Environment]::GetEnvironmentVariable($key)
        if ($null -ne $value) { $safeEnv += "$key=$value" }
    }
    $safeEnv += "PATH=$env:WINDIR\System32;$env:WINDIR"
    $launchAt=[DateTime]::Now
    $watch=[Diagnostics.Stopwatch]::StartNew()
    $handle = [MeteorRestrictedProcess]::Start($game,(Split-Path $game),[string[]]$safeEnv)
    $report.restrictedLaunch=$true
    $report.processHandleRetained=$true
    $report.stage='observe'
    while ($watch.Elapsed.TotalSeconds -lt 25) {
        if ($handle.Exited) {break}
        if ($watch.Elapsed.TotalSeconds -ge 15) { $report.aliveAfter15s=$true }
        $hwnd=[IntPtr]::Zero
        $p=Get-Process -Id $handle.Pid -ErrorAction SilentlyContinue
        if ($null -ne $p) {try {$hwnd=$p.MainWindowHandle}finally{$p.Dispose()}}
        $visible=($hwnd -ne [IntPtr]::Zero -and [MeteorRestrictedProcess]::IsWindowVisible($hwnd))
        if ($visible) {$report.windowEverVisible=$true}
        $report.windowVisible=($report.aliveAfter15s -and $visible)
        if ($visible -and ((-not $report.privateScreenshot) -or $report.windowVisible)) {
            $fg=[MeteorRestrictedProcess]::GetForegroundWindow()
            [uint32]$owner=0
            [void][MeteorRestrictedProcess]::GetWindowThreadProcessId($fg,[ref]$owner)
            if ($owner -eq $handle.Pid) {
                $report.foregroundGameWindow=$true
                $rect=[MeteorRestrictedProcess+RECT]::new()
                if ([MeteorRestrictedProcess]::GetWindowRect($fg,[ref]$rect)) {
                    $w=$rect.Right-$rect.Left;$h=$rect.Bottom-$rect.Top
                    if ($w -gt 0 -and $h -gt 0 -and ([long]$w*$h) -le 5000000) {
                        try {
                            $bmp=[Drawing.Bitmap]::new($w,$h)
                            try {
                                $g=[Drawing.Graphics]::FromImage($bmp)
                                try {$g.CopyFromScreen($rect.Left,$rect.Top,0,0,$bmp.Size)}finally{$g.Dispose()}
                                $bmp.Save((Join-Path $work ('window-'+$Variant+'.png')),[Drawing.Imaging.ImageFormat]::Png)
                                $report.privateScreenshot=$true
                            }finally{$bmp.Dispose()}
                        }catch { Write-Host 'OPEN: game window screenshot unavailable' }
                    }
                }
            }
            if ($report.windowVisible) {break}
        }
        Start-Sleep -Milliseconds 150
    }
    $report.elapsedMs=$watch.ElapsedMilliseconds
    if ($handle.Exited) {
        $report.exitCode=$handle.ExitCode
        $report.exitStatusHex=('0x{0:X8}' -f [uint32]$report.exitCode)
        Start-Sleep -Seconds 3
        try {
            $events=@(Get-WinEvent -FilterHashtable @{LogName='Application'; Id=1000,1001; StartTime=$launchAt} -ErrorAction SilentlyContinue)
            foreach($ev in $events) {
                $data=@{}
                foreach($node in ([xml]$ev.ToXml()).Event.EventData.Data) {
                    if ($null -ne $node -and $node -is [System.Xml.XmlElement]) {
                        $attr=$node.GetAttribute('Name')
                        if ($attr) {$data[$attr]=$node.InnerText}
                    }
                }
                $name=[string]$data['AppName']
                if (-not $name) {$name=[string]$data['P1']}
                if ($name -ine 'Meteor.exe') {continue}
                $module=[IO.Path]::GetFileName([string]$data['ModuleName'])
                if ($module -notmatch '^[A-Za-z0-9_.-]{1,100}$') {$module='unavailable'}
                $exception=[string]$data['ExceptionCode']
                if ($exception -notmatch '^(0x)?[A-Fa-f0-9]{1,16}$') {$exception='unavailable'}
                $report.crashEvents+=@{eventId=$ev.Id; module=$module; exceptionCode=$exception}
                if ($report.crashEvents.Count -ge 5) {break}
            }
        }catch {$report.diagnosticError='event-log-read-failed'}
    }
    $report.startupPassed=$report.aliveAfter15s -and $report.windowVisible -and (-not $handle.Exited)
    $report.stage=if($report.startupPassed){'window-observed'}else{'startup-not-proven'}
} catch {
    $report.stage='error-' + $report.stage
    $report.diagnosticError=$_.Exception.GetType().Name
    Write-Host ("OPEN: " + $_.Exception.GetType().Name + ": " + $_.Exception.Message)
} finally {
    if ($null -ne $handle) { $handle.Dispose() }
    if ($null -ne $proc) { try { [void]$proc.WaitForExit(5000) }finally{$proc.Dispose()} }
    $rules=@(Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object Group -eq $group)
    if ($rules.Count -gt 0) { $rules | Remove-NetFirewallRule }
    $report | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $work ('startup-'+$Variant+'.json')) -Encoding utf8
    $report | ConvertTo-Json -Depth 5 | Write-Output
}
if (-not $report.startupPassed) { exit 2 }
