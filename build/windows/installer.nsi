Unicode true
!include "MUI2.nsh"
Name "Meronpan"
OutFile "..\bin\meronpan-${ARCH}-installer.exe"
InstallDir "$PROGRAMFILES64\Meronpan"
RequestExecutionLevel admin
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Meronpan"
VIAddVersionKey "FileDescription" "Meronpan Installer"
VIAddVersionKey "FileVersion" "${VERSION}"
!define MUI_ICON "icon.ico"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"
Section
  SetShellVarContext all
  SetRegView 64
  SetOutPath $INSTDIR
  File "..\bin\meronpan.exe"
  ; The translation helper is embedded in meronpan.exe since 0.1.7; remove the
  ; separate copy that 0.1.5 and 0.1.6 installed.
  Delete "$INSTDIR\meronpan-bergamot.exe"
  File "MicrosoftEdgeWebview2Setup.exe"
  ExecWait '"$INSTDIR\MicrosoftEdgeWebview2Setup.exe" /silent /install'
  Delete "$INSTDIR\MicrosoftEdgeWebview2Setup.exe"
  CreateShortcut "$SMPROGRAMS\Meronpan.lnk" "$INSTDIR\meronpan.exe"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Meronpan" "DisplayName" "Meronpan"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Meronpan" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Meronpan" "UninstallString" '$\"$INSTDIR\uninstall.exe$\"'
SectionEnd
Section "Uninstall"
  SetShellVarContext all
  SetRegView 64
  Delete "$SMPROGRAMS\Meronpan.lnk"
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Meronpan"
  Delete "$INSTDIR\meronpan.exe"
  Delete "$INSTDIR\meronpan-bergamot.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
