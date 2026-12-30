; One-click setup for the signed-in person: no administrator rights, no pages
; to click through. Installs, adds the Start menu entry and opens Yapp.
Unicode true
Target amd64-unicode
ManifestDPIAware true
ManifestSupportedOS all
RequestExecutionLevel user
SetCompressor /SOLID lzma

!include MUI2.nsh
!include FileFunc.nsh
!include LogicLib.nsh
!include WinVer.nsh

Name "Yapp"
Caption "Yapp setup"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\Yapp"
BrandingText " "
ShowInstDetails nevershow
ShowUninstDetails nevershow
AutoCloseWindow true

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Yapp"
VIAddVersionKey "FileDescription" "Yapp setup"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "CompanyName" "Yapp"
VIAddVersionKey "LegalCopyright" ""

!define UNINSTALL "Software\Microsoft\Windows\CurrentVersion\Uninstall\Yapp"
!define MUI_ICON "yapp.ico"
!define MUI_UNICON "yapp.ico"
!define MUI_INSTFILESPAGE_FINISHHEADER_TEXT "Yapp is installed"
!define MUI_INSTFILESPAGE_FINISHHEADER_SUBTEXT "Opening it now."
!define MUI_PAGE_HEADER_TEXT "Installing Yapp"
!define MUI_PAGE_HEADER_SUBTEXT "It opens by itself in a moment."
!insertmacro MUI_PAGE_INSTFILES
!define MUI_PAGE_HEADER_TEXT "Remove Yapp"
!define MUI_PAGE_HEADER_SUBTEXT "Your AI tools and models stay where they are."
!define MUI_UNCONFIRMPAGE_TEXT_TOP "This removes Yapp, its settings and its list. Nothing you installed with it is touched, and services it started keep running."
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; Asks a running Yapp to close and waits until its file can be replaced.
!macro CloseYapp un
Function ${un}CloseYapp
  StrCpy $1 0
  ${Do}
    ${IfNot} ${FileExists} "$INSTDIR\Yapp.exe"
      Return
    ${EndIf}
    ClearErrors
    FileOpen $0 "$INSTDIR\Yapp.exe" a
    ${IfNot} ${Errors}
      FileClose $0
      Return
    ${EndIf}
    IntOp $2 $1 % 20
    ${If} $2 == 0
      FindWindow $3 "wailsWindow" "Yapp"
      ${If} $3 <> 0
        System::Call 'user32::PostMessageW(p $3, i 0x10, p 0, p 0)'
      ${EndIf}
    ${EndIf}
    Sleep 250
    IntOp $1 $1 + 1
    ${If} $1 >= 60
      StrCpy $1 0
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "Yapp is still open. Close it, then choose Retry." /SD IDCANCEL IDRETRY +3
      SetErrorLevel 2
      Quit
    ${EndIf}
  ${Loop}
FunctionEnd
!macroend
!insertmacro CloseYapp ""
!insertmacro CloseYapp "un."

Function .onInit
  ${IfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "Yapp needs Windows 10 or 11." /SD IDOK
    SetErrorLevel 3
    Quit
  ${EndIf}
FunctionEnd

Section
  SetDetailsPrint none
  SetShellVarContext current
  Call CloseYapp
  SetOutPath "$INSTDIR"
  ClearErrors
  File /oname=Yapp.exe "${EXE}"
  ${If} ${Errors}
    MessageBox MB_OK|MB_ICONSTOP "Yapp.exe could not be written to $INSTDIR." /SD IDOK
    SetErrorLevel 2
    Quit
  ${EndIf}
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Yapp.lnk" "$INSTDIR\Yapp.exe" "" "$INSTDIR\Yapp.exe" 0 SW_SHOWNORMAL "" "Local AI tools on this PC"

  WriteRegStr HKCU "${UNINSTALL}" "DisplayName" "Yapp"
  WriteRegStr HKCU "${UNINSTALL}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL}" "Publisher" "Yapp"
  WriteRegStr HKCU "${UNINSTALL}" "DisplayIcon" "$INSTDIR\Yapp.exe"
  WriteRegStr HKCU "${UNINSTALL}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${UNINSTALL}" "EstimatedSize" $0
  ${GetTime} "" "L" $0 $1 $2 $3 $4 $5 $6
  WriteRegStr HKCU "${UNINSTALL}" "InstallDate" "$2$1$0"
SectionEnd

Function .onInstSuccess
  ${IfNot} ${Silent}
    Exec '"$INSTDIR\Yapp.exe"'
  ${EndIf}
FunctionEnd

Section Uninstall
  SetDetailsPrint none
  SetShellVarContext current
  Call un.CloseYapp
  Delete "$INSTDIR\Yapp.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\Yapp.lnk"
  ; What Yapp keeps for itself: settings, its list, logs and the page cache.
  RMDir /r "$LOCALAPPDATA\Yapp"
  DeleteRegKey HKCU "${UNINSTALL}"
SectionEnd
