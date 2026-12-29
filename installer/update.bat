@echo off
chcp 65001 >nul
setlocal

REM Папка установки = папка, где лежит этот скрипт
set BASE=%~dp0
set UPD=%BASE%update

if not exist "%UPD%\project-manager.exe" (
    echo [ОШИБКА] Не найден %UPD%\project-manager.exe
    if exist "%UPD%" rmdir /S /Q "%UPD%"
    exit /b 1
)

echo Останавливаю службу...
sc stop ProjectManager >nul 2>&1
timeout /t 3 /nobreak >nul

echo Сохраняю резервную копию...
if exist "%BASE%project-manager.exe" copy /Y "%BASE%project-manager.exe" "%BASE%project-manager.exe.bak" >nul
if exist "%BASE%web" (
    if exist "%BASE%web_bak" rmdir /S /Q "%BASE%web_bak"
    xcopy /E /I /Y /Q "%BASE%web" "%BASE%web_bak" >nul
)

echo Заменяю exe...
copy /Y "%UPD%\project-manager.exe" "%BASE%project-manager.exe"
if errorlevel 1 (
    echo [ОШИБКА] Не удалось заменить project-manager.exe
    goto :cleanup
)

echo Заменяю web...
if exist "%UPD%\web" (
    if exist "%BASE%\web" rmdir /S /Q "%BASE%\web"
    xcopy /E /I /Y /Q "%UPD%\web" "%BASE%\web" >nul
)

:cleanup
echo Удаляю временную папку update...
if exist "%UPD%" rmdir /S /Q "%UPD%"

:restart
echo Запускаю службу...
sc start ProjectManager >nul 2>&1

echo Готово.
exit /b 0