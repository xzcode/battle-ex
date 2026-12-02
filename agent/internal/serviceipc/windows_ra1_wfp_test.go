//go:build windows

package serviceipc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Minimal test-only bindings to the documented fwpmu.h/fwpmtypes.h ABI.
// The Windows x64 C union in FWPM_FILTER0 occupies 16 bytes, not a
// concatenation of its UINT64 and GUID alternatives. All input objects
// below are ordinary, aligned Go variables, not a packed custom arena.
// https://learn.microsoft.com/windows/win32/api/fwpmtypes/ns-fwpmtypes-fwpm_filter0
// https://learn.microsoft.com/windows/win32/api/fwpmtypes/ns-fwpmtypes-fwpm_session0
type ra1WFPDisplay struct {
	Name, Description *uint16
}
type ra1WFPSessionABI struct {
	Key                       windows.GUID
	Display                   ra1WFPDisplay
	Flags, Timeout, ProcessID uint32
	SID                       *windows.SID
	Username                  *uint16
	KernelMode                int32
}
type ra1WFPBlob struct {
	Size uint32
	Data *byte
}
type ra1WFPSublayer struct {
	Key      windows.GUID
	Display  ra1WFPDisplay
	Flags    uint32
	Provider *windows.GUID
	Data     ra1WFPBlob
	Weight   uint16
}

// The FWP_VALUE0/FWP_CONDITION_VALUE0 union is pointer-sized on x64.
// This fixture only uses FWP_EMPTY and FWP_BYTE_BLOB_TYPE on input.
type ra1WFPValue struct {
	Type    uint32
	Pointer unsafe.Pointer
}
type ra1WFPCondition struct {
	Field windows.GUID
	Match uint32
	Value ra1WFPValue
}
type ra1WFPAction struct {
	Type uint32
	Key  windows.GUID
}
type ra1WFPFilter struct {
	Key             windows.GUID
	Display         ra1WFPDisplay
	Flags           uint32
	Provider        *windows.GUID
	Data            ra1WFPBlob
	Layer, Sublayer windows.GUID
	Weight          ra1WFPValue
	ConditionCount  uint32
	Condition       *ra1WFPCondition
	Action          ra1WFPAction
	Context         [2]uint64
	Reserved        *windows.GUID
	ID              uint64
	EffectiveWeight ra1WFPValue
}

const (
	ra1WFPDynamic          = 1
	ra1WFPByteBlob         = 12
	ra1WFPBlock            = 0x1001
	ra1WFPClearActionRight = 0x8
	ra1WFPDisabled         = 0x20
	ra1WFPFilterNotFound   = 0x80320003
)

var (
	ra1WFPDLL       = windows.NewLazySystemDLL("fwpuclnt.dll")
	ra1WFPOpenProc  = ra1WFPDLL.NewProc("FwpmEngineOpen0")
	ra1WFPCloseProc = ra1WFPDLL.NewProc("FwpmEngineClose0")
	ra1WFPAppProc   = ra1WFPDLL.NewProc("FwpmGetAppIdFromFileName0")
	ra1WFPFreeProc  = ra1WFPDLL.NewProc("FwpmFreeMemory0")
	ra1WFPSubProc   = ra1WFPDLL.NewProc("FwpmSubLayerAdd0")
	ra1WFPAddProc   = ra1WFPDLL.NewProc("FwpmFilterAdd0")
	ra1WFPGetProc   = ra1WFPDLL.NewProc("FwpmFilterGetByKey0")
)

func ra1WFPABI() error {
	// Exact offsets for the Windows x64 SDK types, including alignment
	// padding and the filter context union. Fail closed on other ABIs.
	var f ra1WFPFilter
	var c ra1WFPCondition
	var s ra1WFPSessionABI
	var sl ra1WFPSublayer
	if runtime.GOARCH != "amd64" || unsafe.Sizeof(uintptr(0)) != 8 ||
		unsafe.Sizeof(s) != 72 || unsafe.Offsetof(s.SID) != 48 ||
		unsafe.Sizeof(sl) != 72 || unsafe.Offsetof(sl.Provider) != 40 ||
		unsafe.Offsetof(sl.Weight) != 64 ||
		unsafe.Sizeof(ra1WFPBlob{}) != 16 || unsafe.Sizeof(ra1WFPValue{}) != 16 ||
		unsafe.Sizeof(c) != 40 || unsafe.Offsetof(c.Value) != 24 ||
		unsafe.Sizeof(ra1WFPAction{}) != 20 ||
		unsafe.Sizeof(f) != 200 || unsafe.Offsetof(f.ConditionCount) != 112 ||
		unsafe.Offsetof(f.Condition) != 120 || unsafe.Offsetof(f.Action) != 128 ||
		unsafe.Offsetof(f.Context) != 152 || unsafe.Offsetof(f.Reserved) != 168 ||
		unsafe.Offsetof(f.ID) != 176 || unsafe.Offsetof(f.EffectiveWeight) != 184 {
		return fmt.Errorf("unexpected Windows WFP ABI: filter=%d context=%d weight=%d", unsafe.Sizeof(f), unsafe.Offsetof(f.Context), unsafe.Offsetof(f.EffectiveWeight))
	}
	return nil
}

func ra1WFPStatus(op string, status uintptr) error {
	if uint32(status) == 0 {
		return nil
	}
	return fmt.Errorf("%s returned WFP status 0x%08x", op, uint32(status))
}

func ra1WFPGUID(text string) (windows.GUID, error) {
	return windows.GUIDFromString(text)
}

type ra1WFPGuard struct {
	handle windows.Handle
	keys   []windows.GUID
}

func ra1WFPOpen() (*ra1WFPGuard, error) {
	if err := ra1WFPABI(); err != nil {
		return nil, err
	}
	for _, p := range []*windows.LazyProc{ra1WFPOpenProc, ra1WFPCloseProc, ra1WFPAppProc, ra1WFPFreeProc, ra1WFPSubProc, ra1WFPAddProc, ra1WFPGetProc} {
		if err := p.Find(); err != nil {
			return nil, err
		}
	}
	name, err := windows.UTF16PtrFromString("EX Battle RA1 CI dynamic IPv6 isolation")
	if err != nil {
		return nil, err
	}
	s := ra1WFPSessionABI{Display: ra1WFPDisplay{Name: name}, Flags: ra1WFPDynamic, Timeout: 10000}
	var handle windows.Handle
	rc, _, _ := ra1WFPOpenProc.Call(0, 10, 0, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&handle)))
	runtime.KeepAlive(s)
	if err = ra1WFPStatus("FwpmEngineOpen0", rc); err != nil {
		return nil, err
	}
	if handle == 0 {
		return nil, fmt.Errorf("WFP returned a null engine handle")
	}
	return &ra1WFPGuard{handle: handle}, nil
}
func (g *ra1WFPGuard) Close() error {
	if g.handle == 0 {
		return nil
	}
	rc, _, _ := ra1WFPCloseProc.Call(uintptr(g.handle))
	if err := ra1WFPStatus("FwpmEngineClose0", rc); err != nil {
		return err
	}
	g.handle = 0
	return nil
}

func ra1WFPBlobBytes(b *ra1WFPBlob) ([]byte, error) {
	if b == nil || b.Size == 0 || b.Size > 32768 || b.Data == nil {
		return nil, fmt.Errorf("invalid native WFP application blob")
	}
	return unsafe.Slice(b.Data, int(b.Size)), nil
}

func (g *ra1WFPGuard) readback(key windows.GUID, layer, sublayer, appField windows.GUID, want []byte) error {
	var found *ra1WFPFilter
	rc, _, _ := ra1WFPGetProc.Call(uintptr(g.handle), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&found)))
	if err := ra1WFPStatus("FwpmFilterGetByKey0", rc); err != nil {
		return err
	}
	if found == nil {
		return fmt.Errorf("WFP returned an empty filter")
	}
	defer func() { ra1WFPFreeProc.Call(uintptr(unsafe.Pointer(&found))) }()
	if found.Key != key || found.Layer != layer || found.Sublayer != sublayer ||
		found.Action.Type != ra1WFPBlock || found.Flags&ra1WFPDisabled != 0 ||
		found.Flags&ra1WFPClearActionRight == 0 || found.ID == 0 ||
		found.ConditionCount != 1 || found.Condition == nil {
		return fmt.Errorf("WFP effective filter did not match the requested deny")
	}
	c := found.Condition
	if c.Field != appField || c.Match != 0 || c.Value.Type != ra1WFPByteBlob {
		return fmt.Errorf("WFP effective filter application condition mismatch")
	}
	blob, err := ra1WFPBlobBytes((*ra1WFPBlob)(c.Value.Pointer))
	if err != nil {
		return err
	}
	if !bytes.Equal(blob, want) {
		return fmt.Errorf("WFP effective filter application identity mismatch")
	}
	return nil
}

// Deny IPv6 at the two ALE authorization layers for the exact game
// image path only. No global IPv6 or firewall setting is changed.
func ra1BlockIPv6(exe string) (*ra1WFPGuard, error) {
	if !filepath.IsAbs(exe) || !strings.EqualFold(filepath.Base(exe), "ra95-spawn.exe") {
		return nil, fmt.Errorf("invalid RA1 game executable")
	}
	g, err := ra1WFPOpen()
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = g.Close()
		}
	}()
	path, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	var app *ra1WFPBlob
	rc, _, _ := ra1WFPAppProc.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&app)))
	runtime.KeepAlive(path)
	if err = ra1WFPStatus("FwpmGetAppIdFromFileName0", rc); err != nil {
		return nil, err
	}
	if app == nil {
		return nil, fmt.Errorf("missing WFP application identity")
	}
	defer func() { ra1WFPFreeProc.Call(uintptr(unsafe.Pointer(&app))) }()
	appBytes, err := ra1WFPBlobBytes(app)
	if err != nil {
		return nil, err
	}
	sub, err := windows.GenerateGUID()
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString("EX Battle RA1 CI IPv6 deny")
	if err != nil {
		return nil, err
	}
	sl := ra1WFPSublayer{Key: sub, Display: ra1WFPDisplay{Name: name}, Weight: 0xffff}
	rc, _, _ = ra1WFPSubProc.Call(uintptr(g.handle), uintptr(unsafe.Pointer(&sl)), 0)
	runtime.KeepAlive(sl)
	if err = ra1WFPStatus("FwpmSubLayerAdd0", rc); err != nil {
		return nil, err
	}
	field, err := ra1WFPGUID("{d78e1e87-8644-4ea5-9437-d809ecefc971}")
	if err != nil {
		return nil, err
	}
	for _, text := range []string{"{4a72393b-319f-44bc-84c3-ba54dcb3b6b4}", "{a3b42c97-9f04-4672-b87e-cee9c483257f}"} {
		layer, err := ra1WFPGUID(text)
		if err != nil {
			return nil, err
		}
		id, err := windows.GenerateGUID()
		if err != nil {
			return nil, err
		}
		c := ra1WFPCondition{Field: field, Value: ra1WFPValue{Type: ra1WFPByteBlob, Pointer: unsafe.Pointer(app)}}
		f := ra1WFPFilter{Key: id, Display: ra1WFPDisplay{Name: name}, Flags: ra1WFPClearActionRight, Layer: layer, Sublayer: sub, ConditionCount: 1, Condition: &c, Action: ra1WFPAction{Type: ra1WFPBlock}}
		var nativeID uint64
		rc, _, _ = ra1WFPAddProc.Call(uintptr(g.handle), uintptr(unsafe.Pointer(&f)), 0, uintptr(unsafe.Pointer(&nativeID)))
		runtime.KeepAlive(f)
		runtime.KeepAlive(c)
		if err = ra1WFPStatus("FwpmFilterAdd0", rc); err != nil {
			return nil, err
		}
		if nativeID == 0 {
			return nil, fmt.Errorf("missing native filter ID")
		}
		if err = g.readback(id, layer, sub, field, appBytes); err != nil {
			return nil, err
		}
		g.keys = append(g.keys, id)
	}
	ok = true
	return g, nil
}

func TestRA1WFPABI(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("Windows x64 CI fixture only")
	}
	if err := ra1WFPABI(); err != nil {
		t.Fatal(err)
	}
}

func TestRA1NativeWFPPreflight(t *testing.T) {
	if os.Getenv("BATTLE_DUAL_MODE") != "ra1" || os.Getenv("BATTLE_RA1_NATIVE_PREFLIGHT") != "true" {
		t.Skip("explicit RA1 disposable-runner preflight only")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_OS") != "Windows" ||
		os.Getenv("GITHUB_REPOSITORY") != "xzcode/ex-battle" || os.Getenv("GITHUB_REF") != "refs/heads/master" {
		t.Fatal("not an authorized RA1 CI run")
	}
	root := os.Getenv("BATTLE_CI_RA1_DIR")
	expected := filepath.Join(os.Getenv("RUNNER_TEMP"), "battle-ex-ra1-ci", "unpacked", "app")
	if root == "" || !strings.EqualFold(filepath.Clean(root), filepath.Clean(expected)) {
		t.Fatal("invalid RA1 disposable directory")
	}
	exe := filepath.Join(root, "ra95-spawn.exe")
	ra1SHA(t, exe, ra1ExecutableSHA)
	for i := 0; i < 4; i++ {
		// Exercise real allocation/GC repeatedly: the previous library
		// crashed nondeterministically on one of two runners.
		runtime.GC()
		g, err := ra1BlockIPv6(exe)
		if err != nil {
			t.Fatal(err)
		}
		keys := append([]windows.GUID(nil), g.keys...)
		if err = g.Close(); err != nil {
			t.Fatal(err)
		}
		check, err := ra1WFPOpen()
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer func() {
				if err := check.Close(); err != nil {
					t.Error(err)
				}
			}()
			for _, key := range keys {
				var found *ra1WFPFilter
				rc, _, _ := ra1WFPGetProc.Call(uintptr(check.handle), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&found)))
				if found != nil {
					ra1WFPFreeProc.Call(uintptr(unsafe.Pointer(&found)))
				}
				if uint32(rc) != ra1WFPFilterNotFound {
					t.Errorf("dynamic WFP filter still present or lookup failed: 0x%08x", uint32(rc))
				}
			}
		}()
	}
	t.Log("PASS: four native WFP create/readback/close cycles, dynamic filters removed")
}
