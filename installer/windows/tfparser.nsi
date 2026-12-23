; TopFrag Stats' Windows installer: NSIS, built on Linux by build.sh.
; Per user, in %LOCALAPPDATA%\Programs\TopFrag Stats: no admin prompt to install, update or uninstall.
; It adds no startup entry: start at sign-in is the user's choice, in the first-run
; wizard and Settings. The service adds the startup entry and CS2's config when the user turns
; them on, and `tfparserd -uninstall` removes them. The data in %LOCALAPPDATA%\TopFrag Stats is kept unless the
; user ticks the box on the uninstaller's last page.

Unicode true
ManifestDPIAware true
!include "MUI2.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

!ifndef VERSION
  !error "build.sh defines VERSION (e.g. 0.1.0)"
!endif
!ifndef SRC
  !error "build.sh defines SRC, the folder with the Windows binaries"
!endif
!ifndef ICON
  !error "build.sh defines ICON, TopFrag Stats' .ico"
!endif
!ifndef OUT
  !define OUT "TopFragStats-${VERSION}-setup.exe"
!endif

!define APP "TopFrag Stats"
; The app was called TFParser up to 0.9.1. This key keeps that name, so an update finds the installed
; copy and stays in its folder; Windows shows DisplayName.
!define OLD_APP "TFParser"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${OLD_APP}"
!define APP_IDS "Software\Classes\AppUserModelId"

Name "${APP}"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\TopFrag Stats"
InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation"
RequestExecutionLevel user
SetCompressor /SOLID lzma
BrandingText "${APP} ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "${APP}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "${APP} setup"
VIAddVersionKey "LegalCopyright" ""

!define MUI_ABORTWARNING
!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_WELCOMEPAGE_TEXT "This installs ${APP} ${VERSION} for your Windows account only, with no administrator rights.$\r$\n$\r$\nIf TopFrag Stats is running, it's closed first. Your stats and settings are kept."
!define MUI_FINISHPAGE_RUN "$INSTDIR\tfparser-ui.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Open TopFrag Stats"
; The second box on the last page, ticked: MUI's "show readme"
; box, made to create the desktop shortcut when Finish is pressed.
!define MUI_FINISHPAGE_SHOWREADME ""
!define MUI_FINISHPAGE_SHOWREADME_TEXT "Create a desktop shortcut"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION DesktopShortcut
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
UninstPage custom un.DataPage un.DataPageLeave
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

; Leftover processes after the service stopped (a window or tray that didn't close in time).
!macro KillLeftovers
  nsExec::Exec 'taskkill /F /IM tfparser-ui.exe'
  Pop $0
  nsExec::Exec 'taskkill /F /IM tfparser-tray.exe'
  Pop $0
  nsExec::Exec 'taskkill /F /IM tfparser-worker.exe'
  Pop $0
  nsExec::Exec 'taskkill /F /IM tfparser-downloader.exe'
  Pop $0
!macroend

; /UPDATE, with /S: the app runs its own update, and is opened again at the end.
Var Updating

Function .onInit
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} $0 "/UPDATE" $1
  ${IfNot} ${Errors}
    StrCpy $Updating "1"
  ${EndIf}
FunctionEnd

; Also after an update that failed: the app isn't left closed.
Function .onInstFailed
  ${If} $Updating == "1"
    Exec '"$INSTDIR\tfparser-ui.exe"'
  ${EndIf}
FunctionEnd

Section "TopFrag Stats"
  ; Stop a running TopFrag Stats (this install's or any other on the same port) with the new service's
  ; -quit, so its files can be replaced.
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${SRC}\tfparserd.exe"
  DetailPrint "Closing TopFrag Stats if it's running…"
  nsExec::ExecToLog '"$PLUGINSDIR\tfparserd.exe" -quit'
  Pop $0
  ${If} $0 != 0
    DetailPrint "TopFrag Stats' service didn't stop by itself ($0); closing it."
    nsExec::Exec 'taskkill /F /IM tfparserd.exe'
    Pop $0
  ${EndIf}
  !insertmacro KillLeftovers
  Delete "$PLUGINSDIR\tfparserd.exe"
  ${If} $Updating == "1"
    Sleep 1000 ; Windows lets go of a closed program's file a moment later
  ${EndIf}

  SetOutPath "$INSTDIR"
  File "${SRC}\tfparserd.exe"
  File "${SRC}\tfparser-worker.exe"
  File "${SRC}\tfparser-downloader.exe"
  File "${SRC}\tfparser-ui.exe"
  File "${SRC}\tfparser-tray.exe"
  File "${SRC}\libunwind.dll"
  File "${SRC}\LICENSES.txt"
  WriteUninstaller "$INSTDIR\Uninstall ${APP}.exe"

  CreateShortcut "$SMPROGRAMS\${APP}.lnk" "$INSTDIR\tfparser-ui.exe" "" "$INSTDIR\tfparser-ui.exe" 0

  ; What the old name left: the shortcuts (the desktop's is replaced if it was there), the
  ; uninstaller and the notifications' sender.
  ${If} ${FileExists} "$DESKTOP\${OLD_APP}.lnk"
    Call DesktopShortcut
    Delete "$DESKTOP\${OLD_APP}.lnk"
  ${EndIf}
  Delete "$SMPROGRAMS\${OLD_APP}.lnk"
  Delete "$INSTDIR\Uninstall ${OLD_APP}.exe"
  DeleteRegKey HKCU "${APP_IDS}\${OLD_APP}"

  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\tfparser-ui.exe"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\Uninstall TopFrag Stats.exe"'
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall TopFrag Stats.exe" /S'
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" $0

  ; Nothing starts by itself on a first install: the finish page's "Open TopFrag Stats" (ticked) or the Start menu entry
  ; opens the window, which starts the service.
  ${If} $Updating == "1"
    Exec '"$INSTDIR\tfparser-ui.exe"'
  ${EndIf}
SectionEnd

Function DesktopShortcut
  CreateShortcut "$DESKTOP\${APP}.lnk" "$INSTDIR\tfparser-ui.exe" "" "$INSTDIR\tfparser-ui.exe" 0
FunctionEnd

; The uninstaller's last question: keep the data (default) or delete it too.
Var DeleteData
Var DeleteBox

; The data folder, as the service finds it (config.DataDir): the old name's while it's the one in use.
Var Data
Function un.onInit
  StrCpy $Data "$LOCALAPPDATA\${APP}"
  ${IfNot} ${FileExists} "$Data\tfparser.db"
  ${AndIf} ${FileExists} "$LOCALAPPDATA\${OLD_APP}\*.*"
    StrCpy $Data "$LOCALAPPDATA\${OLD_APP}"
  ${EndIf}
FunctionEnd

Function un.DataPage
  !insertmacro MUI_HEADER_TEXT "Your TopFrag Stats data" "Choose whether to keep your stats for a later install."
  nsDialogs::Create 1018
  Pop $0
  ${NSD_CreateLabel} 0 0 100% 48u "Your stats, match history, backups and settings are in $Data. They're kept unless you tick the box, so installing TopFrag Stats again picks up where you left off."
  Pop $0
  ${NSD_CreateCheckbox} 0 56u 100% 12u "Also delete my TopFrag Stats data and saved Steam logins"
  Pop $DeleteBox
  ${NSD_CreateLabel} 0 74u 100% 24u "Backups saved to another folder (Settings > Backup) are never deleted."
  Pop $0
  nsDialogs::Show
FunctionEnd

Function un.DataPageLeave
  ${NSD_GetState} $DeleteBox $DeleteData
FunctionEnd

Section "Uninstall"
  ; Stop the service, then undo what it set up outside its data folder: CS2's config and the
  ; startup entry; with the box ticked, also the saved Steam keys and logins.
  DetailPrint "Closing TopFrag Stats and removing its CS2 config and startup entry…"
  ${If} $DeleteData == ${BST_CHECKED}
    nsExec::ExecToLog '"$INSTDIR\tfparserd.exe" -uninstall -purge'
  ${Else}
    nsExec::ExecToLog '"$INSTDIR\tfparserd.exe" -uninstall'
  ${EndIf}
  Pop $0
  ${If} $0 != 0
    DetailPrint "Some of TopFrag Stats' settings outside its folder couldn't be removed ($0)."
    nsExec::Exec 'taskkill /F /IM tfparserd.exe'
    Pop $0
  ${EndIf}
  !insertmacro KillLeftovers

  Delete "$INSTDIR\tfparserd.exe"
  Delete "$INSTDIR\tfparser-worker.exe"
  Delete "$INSTDIR\tfparser-downloader.exe"
  Delete "$INSTDIR\tfparser-ui.exe"
  Delete "$INSTDIR\tfparser-tray.exe"
  Delete "$INSTDIR\libunwind.dll"
  Delete "$INSTDIR\LICENSES.txt"
  Delete "$INSTDIR\Uninstall TopFrag Stats.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\${APP}.lnk"
  Delete "$DESKTOP\${APP}.lnk"
  DeleteRegKey HKCU "${UNINST_KEY}"
  DeleteRegKey HKCU "${APP_IDS}\TopFragStats"

  ${If} $DeleteData == ${BST_CHECKED}
    DetailPrint "Deleting $Data…"
    RMDir /r "$Data"
  ${EndIf}
SectionEnd
