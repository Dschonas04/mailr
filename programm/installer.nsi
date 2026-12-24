; Installiert Mailr für den angemeldeten Benutzer, ohne Adminrechte.
Unicode true
!include "MUI2.nsh"
Name "Mailr"
OutFile "${ZIEL}"
InstallDir "$LOCALAPPDATA\Programs\Mailr"
RequestExecutionLevel user
SetCompressor /SOLID lzma
!define MUI_ICON "${ICO}"
!define MUI_FINISHPAGE_RUN "$INSTDIR\Mailr.exe"
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "German"
!define REG "Software\Microsoft\Windows\CurrentVersion\Uninstall\Mailr"

Section
  ; Läuft Mailr noch, sind die Dateien gesperrt. Ohne /F: es darf sauber enden.
  IfFileExists "$INSTDIR\Mailr.exe" 0 frei
  nsExec::Exec 'taskkill /IM Mailr.exe'
  StrCpy $1 0
  warten:
    ClearErrors
    FileOpen $0 "$INSTDIR\Mailr.exe" a
    IfErrors 0 zu
    IntOp $1 $1 + 1
    IntCmp $1 40 abbruch
    Sleep 500
    Goto warten
  abbruch:
    MessageBox MB_OK "Bitte Mailr beenden und die Installation noch einmal starten." /SD IDOK
    SetErrorLevel 1
    Abort
  zu:
    FileClose $0
    Sleep 1000
    RMDir /r "$INSTDIR\resources"
  frei:
  SetOutPath "$INSTDIR"
  File /r "${QUELLE}/*"
  WriteUninstaller "$INSTDIR\Entfernen.exe"
  CreateShortcut "$SMPROGRAMS\Mailr.lnk" "$INSTDIR\Mailr.exe"
  WriteRegStr HKCU "${REG}" "DisplayName" "Mailr"
  WriteRegStr HKCU "${REG}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REG}" "Publisher" "Dschonas04"
  WriteRegStr HKCU "${REG}" "DisplayIcon" "$INSTDIR\Mailr.exe"
  WriteRegStr HKCU "${REG}" "UninstallString" '"$INSTDIR\Entfernen.exe"'
SectionEnd

; Einstellungen und Post unter %APPDATA%\Mailr bleiben liegen.
Section "Uninstall"
  nsExec::Exec 'taskkill /IM Mailr.exe'
  Sleep 3000
  RMDir /r "$INSTDIR"
  Delete "$SMPROGRAMS\Mailr.lnk"
  DeleteRegKey HKCU "${REG}"
SectionEnd
