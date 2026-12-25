; AiDog Windows installer for the Go build.
;
; An update from the Tauri app must land on the same installation, so directory, registry keys,
; executable name and command line switches follow tauri-bundler 2.12.4's installer.nsi (defaults of
; this project: currentUser, publisher "aidog"). The Tauri updater of old installs runs this file
; with: /P /UPDATE /R /ARGS <args>.
;
; Build: packaging/windows/build.sh <version> <aidog.exe> <out.exe>

Unicode true
ManifestDPIAware true
ManifestDPIAwareness PerMonitorV2
SetCompressor /SOLID lzma

!include MUI2.nsh
!include FileFunc.nsh
!include LogicLib.nsh
!include x64.nsh
!include StrFunc.nsh
!include "Win\RestartManager.nsh"
${StrCase}
${StrLoc}

!ifndef VERSION
  !error "pass /DVERSION=x.y.z"
!endif
!ifndef MAINBINARYSRCPATH
  !error "pass /DMAINBINARYSRCPATH=path\to\aidog.exe"
!endif
!ifndef OUTFILE
  !error "pass /DOUTFILE=AiDog_x64-setup.exe"
!endif

!define PRODUCTNAME "AiDog"
!define MANUFACTURER "aidog"
!define MAINBINARYNAME "aidog"
!define BUNDLEID "com.aidog.desktop"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCTNAME}"
!define MANUKEY "Software\${MANUFACTURER}"
!define MANUPRODUCTKEY "${MANUKEY}\${PRODUCTNAME}"
!define RUNKEY "Software\Microsoft\Windows\CurrentVersion\Run"
!define WEBVIEW2APPGUID "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

Name "${PRODUCTNAME}"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\${PRODUCTNAME}"
RequestExecutionLevel user

Var PassiveMode
Var UpdateMode
Var NoShortcutMode

!define MUI_ICON "..\..\src-tauri\icons\icon.ico"
!define MUI_UNICON "..\..\src-tauri\icons\icon.ico"
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!insertmacro MUI_PAGE_LICENSE "..\..\LICENSE"
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\${MAINBINARYNAME}.exe"
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

!macro SetContext
  SetShellVarContext current
  ${If} ${RunningX64}
    SetRegView 64
  ${EndIf}
!macroend

!macro ReadFlag FLAG VAR
  ClearErrors
  ${GetOptions} $CMDLINE ${FLAG} $R0
  ${IfNot} ${Errors}
    StrCpy ${VAR} 1
  ${EndIf}
!macroend

; Stops the app holding this very executable (Restart Manager, as Tauri), not every aidog.exe.
!macro CloseApp
  !define UniqueID ${__LINE__}
  !insertmacro RestartManager_StartSession $R0
  ${If} $R0 != ""
    !insertmacro RestartManager_RegisterFile $R0 "$INSTDIR\${MAINBINARYNAME}.exe"
    ${If} $0 = 0
      System::Call 'RSTRTMGR::RmGetList(p R0, *i .r1, *i .r2, p 0, *i .r3) i .r0'
      ${If} $0 = 234 ; ERROR_MORE_DATA: somebody holds the file
        ${IfNot} ${Silent}
        ${AndIf} $PassiveMode != 1
          MessageBox MB_OKCANCEL "${PRODUCTNAME} is running. It will be closed to continue." IDOK kill_${UniqueID}
          !insertmacro RestartManager_EndSession $R0
          Abort
        ${EndIf}
        kill_${UniqueID}:
        System::Call 'RSTRTMGR::RmShutdown(p R0, i ${RmForceShutdown}, p 0) i .r0'
        ${If} $0 != 0
          !insertmacro RestartManager_EndSession $R0
          Abort "Failed to close ${PRODUCTNAME}"
        ${EndIf}
      ${EndIf}
    ${EndIf}
    !insertmacro RestartManager_EndSession $R0
  ${EndIf}
  !undef UniqueID
!macroend

Function .onInit
  !insertmacro ReadFlag "/P" $PassiveMode
  !insertmacro ReadFlag "/NS" $NoShortcutMode
  !insertmacro ReadFlag "/UPDATE" $UpdateMode
  !insertmacro SetContext
  ReadRegStr $4 SHCTX "${MANUPRODUCTKEY}" ""
  ${If} $4 != ""
    StrCpy $INSTDIR $4
  ${EndIf}
FunctionEnd

Function SkipIfPassive
  ${IfThen} $PassiveMode = 1 ${|} Abort ${|}
FunctionEnd

; A Tauri MSI installation is removed first, or there would be two (PageReinstall in Tauri's script).
Section "-Remove WiX installation"
  StrCpy $0 0
  wix_loop:
    EnumRegKey $1 HKLM "SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall" $0
    StrCmp $1 "" wix_done
    IntOp $0 $0 + 1
    ReadRegStr $R0 HKLM "SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\$1" "DisplayName"
    ReadRegStr $R1 HKLM "SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\$1" "Publisher"
    StrCmp "$R0$R1" "${PRODUCTNAME}${MANUFACTURER}" 0 wix_loop
    ReadRegStr $R2 HKLM "SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\$1" "UninstallString"
    ${StrCase} $R1 $R2 "L"
    ${StrLoc} $R0 $R1 "msiexec" ">"
    StrCmp $R0 0 0 wix_done
    ExecWait "$R2" $3
    ${If} $3 <> 0
      Abort "Could not remove the previous installation"
    ${EndIf}
  wix_done:
SectionEnd

Section "-WebView2"
  ${If} $UpdateMode = 1
    Return
  ${EndIf}
  ReadRegStr $4 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\${WEBVIEW2APPGUID}" "pv"
  ${If} $4 == ""
    ReadRegStr $4 HKCU "SOFTWARE\Microsoft\EdgeUpdate\Clients\${WEBVIEW2APPGUID}" "pv"
  ${EndIf}
  ${If} $4 == ""
    Delete "$TEMP\MicrosoftEdgeWebview2Setup.exe"
    NSISdl::download "https://go.microsoft.com/fwlink/p/?LinkId=2124703" "$TEMP\MicrosoftEdgeWebview2Setup.exe"
    Pop $0
    ${If} $0 != "success"
      Abort "Could not download the WebView2 runtime"
    ${EndIf}
    ExecWait '"$TEMP\MicrosoftEdgeWebview2Setup.exe" /silent /install' $1
    ${If} $1 != 0
      Abort "Could not install the WebView2 runtime"
    ${EndIf}
  ${EndIf}
SectionEnd

Section "-Install"
  SetOutPath $INSTDIR
  !insertmacro CloseApp
  File "/oname=${MAINBINARYNAME}.exe" "${MAINBINARYSRCPATH}"

  WriteRegStr SHCTX "Software\Classes\aidog" "URL Protocol" ""
  WriteRegStr SHCTX "Software\Classes\aidog" "" "URL:${BUNDLEID} protocol"
  WriteRegStr SHCTX "Software\Classes\aidog\DefaultIcon" "" "$\"$INSTDIR\${MAINBINARYNAME}.exe$\",0"
  WriteRegStr SHCTX "Software\Classes\aidog\shell\open\command" "" "$\"$INSTDIR\${MAINBINARYNAME}.exe$\" $\"%1$\""

  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr SHCTX "${MANUPRODUCTKEY}" "" $INSTDIR

  ReadRegStr $1 SHCTX "${UNINSTKEY}" "MainBinaryName"
  ${If} $1 != ""
  ${AndIf} $1 != "${MAINBINARYNAME}.exe"
    Delete "$INSTDIR\$1"
  ${EndIf}
  WriteRegStr SHCTX "${UNINSTKEY}" "MainBinaryName" "${MAINBINARYNAME}.exe"
  WriteRegStr SHCTX "${UNINSTKEY}" "DisplayName" "${PRODUCTNAME}"
  WriteRegStr SHCTX "${UNINSTKEY}" "DisplayIcon" "$\"$INSTDIR\${MAINBINARYNAME}.exe$\""
  WriteRegStr SHCTX "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr SHCTX "${UNINSTKEY}" "Publisher" "${MANUFACTURER}"
  WriteRegStr SHCTX "${UNINSTKEY}" "InstallLocation" "$\"$INSTDIR$\""
  WriteRegStr SHCTX "${UNINSTKEY}" "UninstallString" "$\"$INSTDIR\uninstall.exe$\""
  WriteRegDWORD SHCTX "${UNINSTKEY}" "NoModify" "1"
  WriteRegDWORD SHCTX "${UNINSTKEY}" "NoRepair" "1"
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD SHCTX "${UNINSTKEY}" "EstimatedSize" "$0"

  ; An update keeps whatever shortcuts the user has: they point at the same path.
  ${If} $UpdateMode != 1
  ${AndIf} $NoShortcutMode != 1
    CreateShortcut "$SMPROGRAMS\${PRODUCTNAME}.lnk" "$INSTDIR\${MAINBINARYNAME}.exe"
    CreateShortcut "$DESKTOP\${PRODUCTNAME}.lnk" "$INSTDIR\${MAINBINARYNAME}.exe"
  ${EndIf}

  ${If} $PassiveMode = 1
    SetAutoClose true
  ${EndIf}
SectionEnd

Function .onInstSuccess
  ${If} $PassiveMode = 1
  ${OrIf} ${Silent}
    ClearErrors
    ${GetOptions} $CMDLINE "/R" $R0
    ${IfNot} ${Errors}
      ${GetOptions} $CMDLINE "/ARGS" $R0
      Exec '"$INSTDIR\${MAINBINARYNAME}.exe" $R0'
    ${EndIf}
  ${EndIf}
FunctionEnd

Function un.onInit
  !insertmacro SetContext
  !insertmacro ReadFlag "/P" $PassiveMode
  !insertmacro ReadFlag "/UPDATE" $UpdateMode
FunctionEnd

Section "Uninstall"
  !insertmacro CloseApp
  Delete "$INSTDIR\${MAINBINARYNAME}.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"

  ReadRegStr $R7 SHCTX "Software\Classes\aidog\shell\open\command" ""
  ${If} $R7 == "$\"$INSTDIR\${MAINBINARYNAME}.exe$\" $\"%1$\""
    DeleteRegKey SHCTX "Software\Classes\aidog"
  ${EndIf}
  DeleteRegKey HKCU "${UNINSTKEY}"
  ${If} $UpdateMode != 1
    Delete "$SMPROGRAMS\${PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${PRODUCTNAME}.lnk"
    DeleteRegValue HKCU "${RUNKEY}" "${PRODUCTNAME}"
  ${EndIf}
  ${If} $PassiveMode = 1
  ${OrIf} $UpdateMode = 1
    SetAutoClose true
  ${EndIf}
SectionEnd
