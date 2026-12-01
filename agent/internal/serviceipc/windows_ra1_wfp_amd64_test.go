//go:build windows && amd64

package serviceipc

import "unsafe"

// Windows SDK x64 ABI checks, including correct C union alignment.
var (
	_ [unsafe.Sizeof(ra1WFPSessionABI{}) - 72]byte
	_ [72 - unsafe.Sizeof(ra1WFPSessionABI{})]byte
	_ [unsafe.Offsetof(ra1WFPSessionABI{}.SID) - 48]byte
	_ [48 - unsafe.Offsetof(ra1WFPSessionABI{}.SID)]byte
	_ [unsafe.Sizeof(ra1WFPSublayer{}) - 72]byte
	_ [72 - unsafe.Sizeof(ra1WFPSublayer{})]byte
	_ [unsafe.Offsetof(ra1WFPSublayer{}.Provider) - 40]byte
	_ [40 - unsafe.Offsetof(ra1WFPSublayer{}.Provider)]byte
	_ [unsafe.Offsetof(ra1WFPSublayer{}.Weight) - 64]byte
	_ [64 - unsafe.Offsetof(ra1WFPSublayer{}.Weight)]byte
	_ [unsafe.Sizeof(ra1WFPBlob{}) - 16]byte
	_ [16 - unsafe.Sizeof(ra1WFPBlob{})]byte
	_ [unsafe.Sizeof(ra1WFPValue{}) - 16]byte
	_ [16 - unsafe.Sizeof(ra1WFPValue{})]byte
	_ [unsafe.Sizeof(ra1WFPCondition{}) - 40]byte
	_ [40 - unsafe.Sizeof(ra1WFPCondition{})]byte
	_ [unsafe.Offsetof(ra1WFPCondition{}.Value) - 24]byte
	_ [24 - unsafe.Offsetof(ra1WFPCondition{}.Value)]byte
	_ [unsafe.Sizeof(ra1WFPAction{}) - 20]byte
	_ [20 - unsafe.Sizeof(ra1WFPAction{})]byte
	_ [unsafe.Sizeof(ra1WFPFilter{}) - 200]byte
	_ [200 - unsafe.Sizeof(ra1WFPFilter{})]byte
	_ [unsafe.Offsetof(ra1WFPFilter{}.ConditionCount) - 112]byte
	_ [112 - unsafe.Offsetof(ra1WFPFilter{}.ConditionCount)]byte
	_ [unsafe.Offsetof(ra1WFPFilter{}.Condition) - 120]byte
	_ [120 - unsafe.Offsetof(ra1WFPFilter{}.Condition)]byte
	_ [unsafe.Offsetof(ra1WFPFilter{}.Action) - 128]byte
	_ [128 - unsafe.Offsetof(ra1WFPFilter{}.Action)]byte
	_ [unsafe.Offsetof(ra1WFPFilter{}.Context) - 152]byte
	_ [152 - unsafe.Offsetof(ra1WFPFilter{}.Context)]byte
	_ [unsafe.Offsetof(ra1WFPFilter{}.Reserved) - 168]byte
	_ [168 - unsafe.Offsetof(ra1WFPFilter{}.Reserved)]byte
	_ [unsafe.Offsetof(ra1WFPFilter{}.ID) - 176]byte
	_ [176 - unsafe.Offsetof(ra1WFPFilter{}.ID)]byte
	_ [unsafe.Offsetof(ra1WFPFilter{}.EffectiveWeight) - 184]byte
	_ [184 - unsafe.Offsetof(ra1WFPFilter{}.EffectiveWeight)]byte
)
