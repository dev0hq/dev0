; Canonical per-user NSIS installer for dev0 (compile with makensis).
Unicode true
!include "LogicLib.nsh"

!ifndef APP_VERSION
  !define APP_VERSION "11.0.0"
!endif
!ifndef APP_FILE_VERSION
  !define APP_FILE_VERSION "11.0.0.0"
!endif
!ifndef APP_ARCH
  !define APP_ARCH "amd64"
!endif
!ifndef APP_EXE_PATH
  !define APP_EXE_PATH "..\..\bin\dev0.exe"
!endif
!ifndef DAEMON_EXE_PATH
  !define DAEMON_EXE_PATH "..\..\bin\dev0d.exe"
!endif
!ifndef OUT_FILE
  !define OUT_FILE "..\..\bin\dev0-${APP_ARCH}-installer.exe"
!endif

!define APP_NAME "dev0"
!define COMPANY_NAME "dev0hq"
!define APP_EXE "dev0.exe"
!define DAEMON_EXE "dev0d.exe"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\dev0"

Name "${APP_NAME} ${APP_VERSION}"
OutFile "${OUT_FILE}"
InstallDir "$LOCALAPPDATA\Programs\dev0"
RequestExecutionLevel user

VIProductVersion "${APP_FILE_VERSION}"
VIFileVersion    "${APP_FILE_VERSION}"
VIAddVersionKey "ProductName"     "${APP_NAME}"
VIAddVersionKey "CompanyName"     "${COMPANY_NAME}"
VIAddVersionKey "FileDescription" "A lightweight, Docker-free local dev workbench for Windows"
VIAddVersionKey "ProductVersion"  "${APP_VERSION}"
VIAddVersionKey "FileVersion"     "${APP_FILE_VERSION}"
VIAddVersionKey "LegalCopyright"  "Copyright (c) 2026 Bikash Shrestha"

ManifestDPIAware true

Page components
Page directory
Page instfiles

Function CheckAppNotRunning
  check_loop:
    nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${APP_EXE}" /NH 2>NUL | find /I "${APP_EXE}" >NUL'
    Pop $0
    ${If} $0 == 0
      ${If} ${Silent}
        DetailPrint "Error: ${APP_NAME} (${APP_EXE}) is currently running. Close it before continuing."
        Abort
      ${EndIf}
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "${APP_NAME} (${APP_EXE}) is currently running.$\r$\n$\r$\nPlease close it (including from the system tray) and click Retry." IDRETRY check_loop
      Abort
    ${EndIf}
FunctionEnd

Function un.CheckAppNotRunning
  check_loop:
    nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${APP_EXE}" /NH 2>NUL | find /I "${APP_EXE}" >NUL'
    Pop $0
    ${If} $0 == 0
      ${If} ${Silent}
        DetailPrint "Error: ${APP_NAME} (${APP_EXE}) is currently running. Close it before uninstalling."
        Abort
      ${EndIf}
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "${APP_NAME} (${APP_EXE}) is currently running.$\r$\n$\r$\nPlease close it (including from the system tray) and click Retry." IDRETRY check_loop
      Abort
    ${EndIf}
FunctionEnd

Function StopDaemonIfRunning
  stop_daemon_loop:
    nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${DAEMON_EXE}" /NH 2>NUL | find /I "${DAEMON_EXE}" >NUL'
    Pop $0
    ${If} $0 == 0
      DetailPrint "Stopping running ${DAEMON_EXE} daemon..."
      nsExec::Exec 'cmd.exe /c taskkill /IM "${DAEMON_EXE}" /T >NUL 2>&1'
      Pop $1
      Sleep 1500
      nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${DAEMON_EXE}" /NH 2>NUL | find /I "${DAEMON_EXE}" >NUL'
      Pop $0
      ${If} $0 == 0
        nsExec::Exec 'cmd.exe /c taskkill /F /IM "${DAEMON_EXE}" /T >NUL 2>&1'
        Pop $1
        Sleep 500
        nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${DAEMON_EXE}" /NH 2>NUL | find /I "${DAEMON_EXE}" >NUL'
        Pop $0
        ${If} $0 == 0
          ${If} ${Silent}
            DetailPrint "Error: ${DAEMON_EXE} is still running and could not be stopped."
            Abort
          ${EndIf}
          MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "${DAEMON_EXE} is still running.$\r$\n$\r$\nPlease stop it and click Retry." IDRETRY stop_daemon_loop
          Abort
        ${EndIf}
      ${EndIf}
    ${EndIf}
FunctionEnd

Function un.StopDaemonIfRunning
  un_stop_daemon_loop:
    nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${DAEMON_EXE}" /NH 2>NUL | find /I "${DAEMON_EXE}" >NUL'
    Pop $0
    ${If} $0 == 0
      DetailPrint "Stopping running ${DAEMON_EXE} daemon..."
      nsExec::Exec 'cmd.exe /c taskkill /IM "${DAEMON_EXE}" /T >NUL 2>&1'
      Pop $1
      Sleep 1500
      nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${DAEMON_EXE}" /NH 2>NUL | find /I "${DAEMON_EXE}" >NUL'
      Pop $0
      ${If} $0 == 0
        nsExec::Exec 'cmd.exe /c taskkill /F /IM "${DAEMON_EXE}" /T >NUL 2>&1'
        Pop $1
        Sleep 500
        nsExec::Exec 'cmd.exe /c tasklist /FI "IMAGENAME eq ${DAEMON_EXE}" /NH 2>NUL | find /I "${DAEMON_EXE}" >NUL'
        Pop $0
        ${If} $0 == 0
          ${If} ${Silent}
            DetailPrint "Error: ${DAEMON_EXE} is still running and could not be stopped."
            Abort
          ${EndIf}
          MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "${DAEMON_EXE} is still running.$\r$\n$\r$\nPlease stop it before uninstalling and click Retry." IDRETRY un_stop_daemon_loop
          Abort
        ${EndIf}
      ${EndIf}
    ${EndIf}
FunctionEnd

Section "dev0 (required)" SecMain
  SectionIn RO
  Call CheckAppNotRunning
  Call StopDaemonIfRunning
  SetRegView 64
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${EndIf}
  ${If} $0 == ""
    ReadRegStr $0 HKLM "SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${EndIf}
  ${If} $0 == ""
    DetailPrint "Warning: Microsoft Edge WebView2 Runtime was not detected."
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONEXCLAMATION "Microsoft Edge WebView2 Runtime was not detected.$\r$\n$\r$\nPlease install the Evergreen Runtime before launching ${APP_NAME}:$\r$\nhttps://developer.microsoft.com/en-us/microsoft-edge/webview2/"
    ${EndIf}
  ${EndIf}

  SetOutPath "$INSTDIR"
  File "/oname=${APP_EXE}" "${APP_EXE_PATH}"
  File "/oname=${DAEMON_EXE}" "${DAEMON_EXE_PATH}"
  CreateShortcut "$SMPROGRAMS\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "${COMPANY_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "URLInfoAbout" "https://github.com/dev0hq/dev0"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${APP_EXE}"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" "$\"$INSTDIR\uninstall.exe$\""
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" "$\"$INSTDIR\uninstall.exe$\" /S"
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" 70298
SectionEnd

Section "Desktop shortcut" SecDesktop
  CreateShortcut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}"
SectionEnd

Section "Uninstall"
  Call un.CheckAppNotRunning
  Call un.StopDaemonIfRunning
  SetRegView 64
  Delete "$SMPROGRAMS\${APP_NAME}.lnk"
  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\${DAEMON_EXE}"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNINST_KEY}"
SectionEnd
