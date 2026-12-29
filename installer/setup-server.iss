; ============================================================
; Project Manager — инсталлятор СЕРВЕРА (Служба + Трей)
; ============================================================

#ifndef MyAppVersion
  #define MyAppVersion "0.0.0"
#endif

[Setup]
AppName=Project Manager Server
AppVersion={#MyAppVersion}
AppPublisher=LTD SKTZ (by Shiryaev O.L.)
DefaultDirName={autopf}\Project Manager
DefaultGroupName=Project Manager
DisableProgramGroupPage=yes
OutputDir=..\dist
OutputBaseFilename=ProjectManager-Server-Setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
PrivilegesRequired=admin
ArchitecturesInstallIn64BitMode=x64compatible
SetupIconFile=assets\icon.ico
UninstallDisplayIcon={app}\project-manager-tray.exe

[Languages]
Name: "russian"; MessagesFile: "compiler:Languages\Russian.isl"

[Files]
; Служба
Source: "..\dist\project-manager.exe";       DestDir: "{app}"; Flags: ignoreversion
; Трей
Source: "..\dist\project-manager-tray.exe";  DestDir: "{app}"; Flags: ignoreversion
; Статика и шаблоны
Source: "..\dist\web\*";                     DestDir: "{app}\web"; Flags: ignoreversion recursesubdirs createallsubdirs
; bat-файл обновления
Source: "..\installer\update.bat";           DestDir: "{app}"; Flags: ignoreversion
; Установщик агента (для скачивания пользователями через /download/agent)
Source: "..\dist\downloads\ProjectManager-Agent-Setup.exe"; DestDir: "{app}\downloads"; Flags: ignoreversion

[Dirs]
; Папка для логов — создаём заранее, с правом записи для всех
Name: "{app}\logs"; Permissions: users-modify

[Run]
; 1. Установка службы
Filename: "{app}\project-manager.exe"; Parameters: "-install"; \
    StatusMsg: "Установка службы..."; \
    Flags: runhidden waituntilterminated

; 2. Запуск трея
Filename: "{app}\project-manager-tray.exe"; \
    Description: "Запустить Project Manager Server"; \
    Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "taskkill.exe"; Parameters: "/F /IM project-manager-tray.exe"; \
    Flags: runhidden waituntilterminated; \
    RunOnceId: "KillTray"

Filename: "{app}\project-manager.exe"; Parameters: "-remove"; \
    Flags: runhidden waituntilterminated; \
    RunOnceId: "RemoveService"

[UninstallDelete]
Type: filesandordirs; Name: "{app}\logs"
Type: files;          Name: "{app}\.env"

[Code]
var
  DBPage: TInputQueryWizardPage;
  PgDumpPage: TInputQueryWizardPage;
  PgDumpBrowseBtn: TButton;
  HTTPPage: TInputQueryWizardPage;
  AdminPage: TInputQueryWizardPage;
  ReportsPage: TInputQueryWizardPage;

procedure BrowsePgDumpClick(Sender: TObject);
var
  FileName: String;
  InitDir: String;
begin
  InitDir := ExtractFilePath(PgDumpPage.Values[0]);
  if not DirExists(InitDir) then
    InitDir := '';

  if GetOpenFileName('Выберите pg_dump.exe', FileName, InitDir,
      'pg_dump.exe|pg_dump.exe|Все файлы (*.exe)|*.exe', 'exe') then
  begin
    PgDumpPage.Values[0] := FileName;
  end;
end;

procedure InitializeWizard();
begin
  // --- Страница 1: База данных ---
  DBPage := CreateInputQueryPage(wpSelectDir,
    'Подключение к базе данных',
    'Укажите параметры PostgreSQL',
    'Эти данные будут записаны в .env и использованы приложением.');
  DBPage.Add('Адрес сервера БД (host):', False);
  DBPage.Add('Порт БД:', False);
  DBPage.Add('Пользователь БД:', False);
  DBPage.Add('Пароль БД:', True);
  DBPage.Add('Имя базы данных:', False);

  DBPage.Values[0] := 'localhost';
  DBPage.Values[1] := '5432';
  DBPage.Values[2] := 'postgres';
  DBPage.Values[3] := '';
  DBPage.Values[4] := 'project_manager';

 // --- Страница 2: pg_dump ---
  PgDumpPage := CreateInputQueryPage(DBPage.ID,
    'Утилита pg_dump',
    'Укажите путь к pg_dump.exe (PostgreSQL)',
    'Используется для резервного копирования БД. Обычно лежит в папке PostgreSQL\bin.');
  PgDumpPage.Add('Путь к pg_dump.exe:', False);
  PgDumpPage.Values[0] := 'D:\Program Files\PostgreSQL\18\bin\pg_dump.exe';

  // Кнопка «Обзор…» на странице pg_dump
  PgDumpBrowseBtn := TButton.Create(PgDumpPage);
  PgDumpBrowseBtn.Parent := PgDumpPage.Surface;
  PgDumpBrowseBtn.Caption := 'Обзор…';
  PgDumpBrowseBtn.Left := PgDumpPage.Surface.Width - 110;
  PgDumpBrowseBtn.Top := PgDumpPage.Edits[0].Top - 2;
  PgDumpBrowseBtn.Width := 100;
  PgDumpBrowseBtn.Height := PgDumpPage.Edits[0].Height;
  PgDumpBrowseBtn.OnClick := @BrowsePgDumpClick;

  
 // --- Страница 3: HTTP ---
  HTTPPage := CreateInputQueryPage(PgDumpPage.ID,
    'HTTP-сервер',
    'Параметры веб-интерфейса',
    'Порт, на котором будет открываться веб-интерфейс.');
  HTTPPage.Add('HTTP-порт:', False);
  HTTPPage.Values[0] := '8080';

  // --- Страница 4: Администратор ---
  AdminPage := CreateInputQueryPage(HTTPPage.ID,
    'Администратор приложения',
    'Логин и пароль первого администратора',
    'Создаётся один раз, если таблица users пуста.');
  AdminPage.Add('Логин администратора:', False);
  AdminPage.Add('Пароль администратора:', True);
  AdminPage.Values[0] := 'admin';
  AdminPage.Values[1] := 'admin123';

  // --- Страница 5: Сервер Рапортов ---
  ReportsPage := CreateInputQueryPage(AdminPage.ID,
    'Сервер Рапортов',
    'Укажите адрес API сервера Рапортов сотрудников',
    'Этот адрес будет использоваться для интеграции с базой данных Рапортов. Позже его можно изменить в настройках сервера.');
  ReportsPage.Add('URL Сервера Рапортов:', False);
  ReportsPage.Values[0] := 'http://192.168.0.200:8005/reports/api/database';
end;

function GenerateRandomSecret(): String;
var
  I: Integer;
  Chars: String;
begin
  Chars := 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789';
  Result := '';
  for I := 1 to 48 do
    Result := Result + Chars[Random(Length(Chars)) + 1];
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  ResultCode: Integer;
begin
  Result := True;

  if CurPageID = PgDumpPage.ID then
  begin
    if not FileExists(PgDumpPage.Values[0]) then
    begin
      MsgBox('Файл pg_dump.exe не найден по указанному пути.', mbError, MB_OK);
      Result := False;
      exit;
    end;
    if not Exec(PgDumpPage.Values[0], '--version', '', SW_HIDE, ewWaitUntilTerminated, ResultCode) or (ResultCode <> 0) then
    begin
      MsgBox('Не удалось запустить pg_dump.exe. Проверьте путь.', mbError, MB_OK);
      Result := False;
      exit;
    end;
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  EnvContent: String;
  EnvFile: String;
begin
  if CurStep = ssPostInstall then
  begin
    EnvFile := ExpandConstant('{app}\.env');
    EnvContent :=
      'APP_ENV=production' + #13#10 +
      'HTTP_PORT=' + HTTPPage.Values[0] + #13#10 +
      'DB_HOST=' + DBPage.Values[0] + #13#10 +
      'DB_PORT=' + DBPage.Values[1] + #13#10 +
      'DB_USER=' + DBPage.Values[2] + #13#10 +
      'DB_PASSWORD=' + DBPage.Values[3] + #13#10 +
      'DB_NAME=' + DBPage.Values[4] + #13#10 +
      'DB_SSLMODE=disable' + #13#10 +
      'SESSION_SECRET=' + GenerateRandomSecret() + #13#10 +
      'BOOTSTRAP_ADMIN_USERNAME=' + AdminPage.Values[0] + #13#10 +
      'BOOTSTRAP_ADMIN_PASSWORD=' + AdminPage.Values[1] + #13#10 +
      'BOOTSTRAP_ADMIN_FULLNAME=Администратор' + #13#10 +
      'REPORTS_API_URL=' + ReportsPage.Values[0] + #13#10 +
      'PG_DUMP_PATH=' + PgDumpPage.Values[0] + #13#10;
    SaveStringToFile(EnvFile, UTF8Encode(EnvContent), False);
  end;
end;