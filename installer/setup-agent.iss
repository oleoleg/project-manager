; ============================================================
; Project Manager — инсталлятор КЛИЕНТА (Только Агент)
; ============================================================

#ifndef MyAppVersion
  #define MyAppVersion "0.0.0"
#endif

[Setup]
AppName=Project Manager Agent
AppVersion={#MyAppVersion}
AppPublisher=LTD SKTZ (by Shiryaev O.L.)
; Ставим в LOCALAPPDATA, чтобы не требовать прав администратора
DefaultDirName={localappdata}\Project Manager Agent
DefaultGroupName=Project Manager Agent
DisableProgramGroupPage=yes
OutputDir=..\dist\downloads
OutputBaseFilename=ProjectManager-Agent-Setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
PrivilegesRequired=lowest
ArchitecturesInstallIn64BitMode=x64compatible
SetupIconFile=assets\icon.ico

[Languages]
Name: "russian"; MessagesFile: "compiler:Languages\Russian.isl"

[Files]
Source: "..\dist\pm-agent.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\Project Manager Agent"; Filename: "{app}\pm-agent.exe"
Name: "{group}\Удалить Project Manager Agent"; Filename: "{uninstallexe}"

[Registry]
; Регистрация URL-протокола в HKCU (без прав админа)
Root: HKCU; Subkey: "Software\Classes\pm-agent"; ValueType: string; ValueName: ""; ValueData: "URL:Project Manager Agent Protocol"; Flags: uninsdeletekey
Root: HKCU; Subkey: "Software\Classes\pm-agent"; ValueType: string; ValueName: "URL Protocol"; ValueData: ""; Flags: uninsdeletekey
Root: HKCU; Subkey: "Software\Classes\pm-agent\shell\open\command"; ValueType: string; ValueName: ""; ValueData: """{app}\pm-agent.exe"" ""%1"""; Flags: uninsdeletekey

[UninstallRun]
Filename: "taskkill.exe"; Parameters: "/F /IM pm-agent.exe"; Flags: runhidden waituntilterminated

[UninstallDelete]
; Удаляем остатки старой версии (config + picked_path), если остались
Type: filesandordirs; Name: "{userappdata}\ProjectManager"