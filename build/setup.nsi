; One-click setup for the signed-in person: no administrator rights, no pages
; to click through. Installs, adds the Start menu entry and opens Ximium.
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

Name "Ximium"
Caption "Ximium setup"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\Ximium"
BrandingText "Ximium by XIM"
ShowInstDetails nevershow
ShowUninstDetails nevershow
AutoCloseWindow true

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Ximium"
VIAddVersionKey "FileDescription" "Ximium setup"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "CompanyName" "XIM"
VIAddVersionKey "LegalCopyright" "Copyright 2026 the Ximium authors, GPL 3"

!define UNINSTALL "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ximium"
!define MUI_ICON "ximium.ico"
!define MUI_UNICON "ximium.ico"
!define MUI_INSTFILESPAGE_FINISHHEADER_TEXT "Ximium is installed"
!define MUI_INSTFILESPAGE_FINISHHEADER_SUBTEXT "Opening it now."
!define MUI_PAGE_HEADER_TEXT "Installing Ximium"
!define MUI_PAGE_HEADER_SUBTEXT "It opens by itself in a moment."
!insertmacro MUI_PAGE_INSTFILES
!define MUI_PAGE_HEADER_TEXT "Remove Ximium"
!define MUI_PAGE_HEADER_SUBTEXT "Your AI tools and models stay where they are."
!define MUI_UNCONFIRMPAGE_TEXT_TOP "This removes Ximium, its settings and its list. Nothing you installed with it is touched, and services it started keep running."
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; Asks a running copy to close and waits until its file can be replaced.
; $R0 is that file, $R1 the title of its window.
!macro Close un
Function ${un}Close
  StrCpy $1 0
  ${Do}
    ${IfNot} ${FileExists} "$R0"
      Return
    ${EndIf}
    ClearErrors
    FileOpen $0 "$R0" a
    ${IfNot} ${Errors}
      FileClose $0
      Return
    ${EndIf}
    IntOp $2 $1 % 20
    ${If} $2 == 0
      FindWindow $3 "wailsWindow" "$R1"
      ${If} $3 <> 0
        System::Call 'user32::PostMessageW(p $3, i 0x10, p 0, p 0)'
      ${EndIf}
    ${EndIf}
    Sleep 250
    IntOp $1 $1 + 1
    ${If} $1 >= 60
      StrCpy $1 0
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$R1 is still open. Close it, then choose Retry." /SD IDCANCEL IDRETRY +3
      SetErrorLevel 2
      Quit
    ${EndIf}
  ${Loop}
FunctionEnd
!macroend
!insertmacro Close ""
!insertmacro Close "un."

; Until version 1.0.6 the app was called Yapp.
!define BEFORE "Software\Microsoft\Windows\CurrentVersion\Uninstall\Yapp"
Var Before

Function .onInit
  ${IfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "Ximium needs Windows 10 or 11." /SD IDOK
    SetErrorLevel 3
    Quit
  ${EndIf}
FunctionEnd

Section
  SetDetailsPrint none
  SetShellVarContext current
  StrCpy $R0 "$INSTDIR\Ximium.exe"
  StrCpy $R1 "Ximium"
  Call Close
  ReadRegStr $Before HKCU "${BEFORE}" "InstallLocation"
  ${If} $Before == ""
    StrCpy $Before "$LOCALAPPDATA\Programs\Yapp"
  ${EndIf}
  StrCpy $R0 "$Before\Yapp.exe"
  StrCpy $R1 "Yapp"
  Call Close
  SetOutPath "$INSTDIR"
  ClearErrors
  File /oname=Ximium.exe "${EXE}"
  ${If} ${Errors}
    MessageBox MB_OK|MB_ICONSTOP "Ximium.exe could not be written to $INSTDIR." /SD IDOK
    SetErrorLevel 2
    Quit
  ${EndIf}
  File /oname=licences.txt "${LICENCES}"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Ximium.lnk" "$INSTDIR\Ximium.exe" "" "$INSTDIR\Ximium.exe" 0 SW_SHOWNORMAL "" "All your AI tools. One small window."

  WriteRegStr HKCU "${UNINSTALL}" "DisplayName" "Ximium"
  WriteRegStr HKCU "${UNINSTALL}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL}" "Publisher" "XIM"
  WriteRegStr HKCU "${UNINSTALL}" "URLInfoAbout" "https://ximworks.com/ximium"
  WriteRegStr HKCU "${UNINSTALL}" "DisplayIcon" "$INSTDIR\Ximium.exe"
  WriteRegStr HKCU "${UNINSTALL}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${UNINSTALL}" "EstimatedSize" $0
  ${GetTime} "" "L" $0 $1 $2 $3 $4 $5 $6
  WriteRegStr HKCU "${UNINSTALL}" "InstallDate" "$2$1$0"

  ; The old program goes. Its settings stay: Ximium takes them over when it
  ; starts, see app.Adopt.
  ${If} ${FileExists} "$Before\Yapp.exe"
    Delete "$Before\Yapp.exe"
    Delete "$Before\uninstall.exe"
    RMDir "$Before"
    Delete "$SMPROGRAMS\Yapp.lnk"
    DeleteRegKey HKCU "${BEFORE}"
  ${EndIf}
SectionEnd

Function .onInstSuccess
  ${IfNot} ${Silent}
    Exec '"$INSTDIR\Ximium.exe"'
  ${EndIf}
FunctionEnd

Section Uninstall
  SetDetailsPrint none
  SetShellVarContext current
  StrCpy $R0 "$INSTDIR\Ximium.exe"
  StrCpy $R1 "Ximium"
  Call un.Close
  Delete "$INSTDIR\Ximium.exe"
  Delete "$INSTDIR\licences.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\Ximium.lnk"
  ; What Ximium keeps for itself: settings, its list, logs and the page cache.
  RMDir /r "$LOCALAPPDATA\Ximium"
  ${If} ${FileExists} "$LOCALAPPDATA\Yapp\list.json"
  ${AndIfNot} ${FileExists} "$LOCALAPPDATA\Programs\Yapp\Yapp.exe"
    RMDir /r "$LOCALAPPDATA\Yapp"
  ${EndIf}
  DeleteRegKey HKCU "${UNINSTALL}"
SectionEnd
