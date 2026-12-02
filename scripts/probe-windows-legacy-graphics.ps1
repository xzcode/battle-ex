# Read-only runner readiness probe for legacy x86 Windows graphical games.
# Uses the stock operating-system D3D8 DLL, creates only a temporary local window.
# Does not install, download, start or impersonate a game; no network or input injection.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$OutputPath)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if ($env:OS -ne 'Windows_NT' -or [IntPtr]::Size -ne 4) {
    throw 'Run with the native 32-bit Windows PowerShell executable.'
}
$path = [IO.Path]::GetFullPath($OutputPath)
if ([IO.File]::Exists($path)) { throw 'Output already exists.' }
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;

namespace BattleEx {
    public sealed class LegacyGraphicsResult {
        public string schema = "battle-ex.legacy-x86-graphics.v1";
        public int pointerBits = IntPtr.Size * 8;
        public uint sessionId;
        public int sessionConnectState = -1;
        public string windowStation;
        public string threadDesktop;
        public string inputDesktop;
        public bool activeInteractiveDesktop;
        public bool windowVisible;
        public bool systemD3D8Loaded;
        public bool direct3D8Created;
        public string displayModeHResult;
        public string createDeviceHResult;
        public string presentHResult;
        public int framesPresented;
        public bool graphicsReady;
        public bool ready;
        public string stage = "initial";
    }

    public static class LegacyGraphicsProbe {
        [DllImport("kernel32.dll")] static extern uint GetCurrentProcessId();
        [DllImport("kernel32.dll")] static extern uint GetCurrentThreadId();
        [DllImport("kernel32.dll", SetLastError=true)] static extern bool ProcessIdToSessionId(uint pid, out uint session);
        [DllImport("wtsapi32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
        static extern bool WTSQuerySessionInformationW(IntPtr server, uint session, int info, out IntPtr buf, out uint bytes);
        [DllImport("wtsapi32.dll")] static extern void WTSFreeMemory(IntPtr buf);
        [DllImport("user32.dll")] static extern IntPtr GetProcessWindowStation();
        [DllImport("user32.dll")] static extern IntPtr GetThreadDesktop(uint thread);
        [DllImport("user32.dll", SetLastError=true)] static extern IntPtr OpenInputDesktop(uint flags, bool inherit, uint access);
        [DllImport("user32.dll")] static extern bool CloseDesktop(IntPtr desktop);
        [DllImport("user32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
        static extern bool GetUserObjectInformationW(IntPtr handle, int index, StringBuilder buf, uint length, out uint needed);
        [DllImport("user32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
        static extern IntPtr CreateWindowExW(uint exStyle, string cls, string title, uint style, int x, int y, int w, int h, IntPtr parent, IntPtr menu, IntPtr instance, IntPtr param);
        [DllImport("user32.dll")] static extern bool ShowWindow(IntPtr window, int cmd);
        [DllImport("user32.dll")] static extern bool UpdateWindow(IntPtr window);
        [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr window);
        [DllImport("user32.dll")] static extern bool DestroyWindow(IntPtr window);
        [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
        static extern IntPtr LoadLibraryExW(string dll, IntPtr file, uint flags);
        [DllImport("kernel32.dll", CharSet=CharSet.Ansi, ExactSpelling=true)]
        static extern IntPtr GetProcAddress(IntPtr module, string name);
        [DllImport("kernel32.dll")] static extern bool FreeLibrary(IntPtr module);

        // Minimal native D3D8 ABI declarations, not D3D9.
        // D3DPRESENT_PARAMETERS uses 13 32-bit fields on x86.
        [StructLayout(LayoutKind.Sequential)]
        struct DisplayMode { public uint Width, Height, RefreshRate, Format; }
        [StructLayout(LayoutKind.Sequential)]
        struct PresentParameters {
            public uint Width, Height, Format, Count, MultiSample, SwapEffect;
            public IntPtr Window;
            public int Windowed, EnableAutoDepthStencil;
            public uint DepthStencilFormat, Flags, FullScreenRefreshRate, PresentationInterval;
        }
        [UnmanagedFunctionPointer(CallingConvention.StdCall)] delegate IntPtr Create8(uint version);
        [UnmanagedFunctionPointer(CallingConvention.StdCall)] delegate uint Release(IntPtr self);
        [UnmanagedFunctionPointer(CallingConvention.StdCall)] delegate int GetDisplayMode(IntPtr self, uint adapter, out DisplayMode mode);
        [UnmanagedFunctionPointer(CallingConvention.StdCall)] delegate int CreateDevice(IntPtr self, uint adapter, uint deviceType, IntPtr focus, uint flags, ref PresentParameters parameters, out IntPtr device);
        [UnmanagedFunctionPointer(CallingConvention.StdCall)] delegate int Present(IntPtr self, IntPtr source, IntPtr destination, IntPtr overrideWindow, IntPtr dirtyRegion);

        static T Slot<T>(IntPtr obj, int index) where T : class {
            IntPtr vt = Marshal.ReadIntPtr(obj);
            IntPtr f = Marshal.ReadIntPtr(vt, index * IntPtr.Size);
            return (T)(object)Marshal.GetDelegateForFunctionPointer(f, typeof(T));
        }
        static string Name(IntPtr h) {
            if (h == IntPtr.Zero) return null;
            uint needed;
            var b = new StringBuilder(256);
            return GetUserObjectInformationW(h, 2, b, 512, out needed) ? b.ToString() : null;
        }
        static string Hr(int hr) { return "0x" + unchecked((uint)hr).ToString("X8"); }

        public static LegacyGraphicsResult Run() {
            var r = new LegacyGraphicsResult();
            IntPtr hwnd = IntPtr.Zero, module = IntPtr.Zero, d3d = IntPtr.Zero, device = IntPtr.Zero;
            if (IntPtr.Size != 4 || Marshal.SizeOf(typeof(PresentParameters)) != 52 || Marshal.SizeOf(typeof(DisplayMode)) != 16)
                throw new InvalidOperationException("Unexpected D3D8 x86 ABI.");
            try {
                r.stage = "desktop";
                uint sid;
                if (ProcessIdToSessionId(GetCurrentProcessId(), out sid)) {
                    r.sessionId = sid;
                    IntPtr data;
                    uint n;
                    if (WTSQuerySessionInformationW(IntPtr.Zero, sid, 8, out data, out n)) {
                        try { if (n >= 4) r.sessionConnectState = Marshal.ReadInt32(data); }
                        finally { WTSFreeMemory(data); }
                    }
                }
                r.windowStation = Name(GetProcessWindowStation());
                r.threadDesktop = Name(GetThreadDesktop(GetCurrentThreadId()));
                IntPtr input = OpenInputDesktop(0, false, 1);
                if (input != IntPtr.Zero) {
                    try { r.inputDesktop = Name(input); }
                    finally { CloseDesktop(input); }
                }
                r.activeInteractiveDesktop = r.sessionId != 0 && r.sessionConnectState == 0 &&
                    String.Equals(r.windowStation, "WinSta0", StringComparison.OrdinalIgnoreCase) &&
                    String.Equals(r.threadDesktop, "Default", StringComparison.OrdinalIgnoreCase) &&
                    String.Equals(r.threadDesktop, r.inputDesktop, StringComparison.OrdinalIgnoreCase);

                r.stage = "window";
                hwnd = CreateWindowExW(0, "STATIC", "EX Battle D3D8 readiness", 0x00CF0000,
                    40, 40, 320, 240, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero);
                if (hwnd == IntPtr.Zero) return r;
                ShowWindow(hwnd, 4);
                UpdateWindow(hwnd);
                r.windowVisible = IsWindowVisible(hwnd);

                r.stage = "system-d3d8";
                module = LoadLibraryExW("d3d8.dll", IntPtr.Zero, 0x800);
                r.systemD3D8Loaded = module != IntPtr.Zero;
                if (!r.systemD3D8Loaded) return r;
                IntPtr f = GetProcAddress(module, "Direct3DCreate8");
                if (f == IntPtr.Zero) return r;
                var create = (Create8)Marshal.GetDelegateForFunctionPointer(f, typeof(Create8));
                d3d = create(220);
                r.direct3D8Created = d3d != IntPtr.Zero;
                if (!r.direct3D8Created) return r;
                r.stage = "display-mode";
                DisplayMode mode;
                int hr = Slot<GetDisplayMode>(d3d, 8)(d3d, 0, out mode);
                r.displayModeHResult = Hr(hr);
                if (hr < 0) return r;

                r.stage = "device";
                var pp = new PresentParameters();
                pp.Width = 256; pp.Height = 192; pp.Format = mode.Format;
                pp.Count = 1; pp.SwapEffect = 1; pp.Window = hwnd; pp.Windowed = 1;
                // HAL device with software vertex processing. This tests the
                // stock graphics implementation, not a game-specific wrapper.
                hr = Slot<CreateDevice>(d3d, 15)(d3d, 0, 1, hwnd, 0x20, ref pp, out device);
                r.createDeviceHResult = Hr(hr);
                if (hr < 0 || device == IntPtr.Zero) return r;

                r.stage = "present";
                for (int i = 0; i < 3; ++i) {
                    hr = Slot<Present>(device, 15)(device, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero);
                    r.presentHResult = Hr(hr);
                    if (hr < 0) return r;
                    ++r.framesPresented;
                }
                r.graphicsReady = r.framesPresented == 3;
                r.ready = r.graphicsReady && r.activeInteractiveDesktop && r.windowVisible;
                r.stage = r.ready ? "ready" : "desktop-not-ready";
                return r;
            } finally {
                if (device != IntPtr.Zero) Slot<Release>(device, 2)(device);
                if (d3d != IntPtr.Zero) Slot<Release>(d3d, 2)(d3d);
                if (module != IntPtr.Zero) FreeLibrary(module);
                if (hwnd != IntPtr.Zero) DestroyWindow(hwnd);
            }
        }
    }
}
'@
$result = [BattleEx.LegacyGraphicsProbe]::Run()
$json = $result | ConvertTo-Json -Depth 4
$stream = [IO.File]::Open($path, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
try {
    $bytes = [Text.UTF8Encoding]::new($false).GetBytes($json)
    $stream.Write($bytes, 0, $bytes.Length)
} finally { $stream.Dispose() }
Write-Output $json
# A failing readiness gate is intentional, not a game result.
if (-not $result.ready) { exit 2 }
