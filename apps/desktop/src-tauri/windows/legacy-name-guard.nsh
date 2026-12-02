; Name-only migration guard. Never execute a registry-supplied command or
; remove an old installation/data automatically.
!macro NSIS_HOOK_PREINSTALL
  Push $0
  ClearErrors
  ReadRegStr $0 HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\Battle EX" "UninstallString"
  StrCmp $0 "" 0 ex_battle_legacy_present
  ReadRegStr $0 HKLM32 "Software\Microsoft\Windows\CurrentVersion\Uninstall\Battle EX" "UninstallString"
  StrCmp $0 "" 0 ex_battle_legacy_present
  ReadRegStr $0 HKLM64 "Software\Microsoft\Windows\CurrentVersion\Uninstall\Battle EX" "UninstallString"
  StrCmp $0 "" 0 ex_battle_legacy_present
  Pop $0
  ClearErrors
  Goto ex_battle_legacy_done
ex_battle_legacy_present:
  Pop $0
  IfSilent ex_battle_legacy_abort
  MessageBox MB_OK|MB_ICONSTOP "Battle EX is already installed. Close it, uninstall the old application from Windows Settings, keep application data, then install EX Battle. The installer will not remove existing data or services."
ex_battle_legacy_abort:
  SetErrorLevel 23
  Abort
ex_battle_legacy_done:
!macroend
