@echo off
chcp 65001 >nul
setlocal EnableDelayedExpansion

cd /d "%~dp0"

echo.
echo === Полная сборка Project Manager + инсталляторы + обновление ===
echo.

set ISCC="D:\Program Files\Inno Setup 7\ISCC.exe"
if not exist %ISCC% (
    echo [ОШИБКА] Inno Setup не найден по пути: %ISCC%
    pause
    exit /b 1
)

REM --- Очистка dist перед сборкой ---
if exist "dist" rmdir /S /Q "dist"
mkdir "dist"

REM --- 1. Серверные бинарники ---
call build-server.bat
if errorlevel 1 (
    echo [ОШИБКА] build-server.bat не удался.
    pause
    exit /b 1
)

REM --- 2. Агент ---
call build-agent.bat
if errorlevel 1 (
    echo [ОШИБКА] build-agent.bat не удался.
    pause
    exit /b 1
)

REM --- Получаем версии из internal/version ---
for /f "usebackq delims=" %%A in (`go run ./cmd/versiondump server`) do set "SERVER_VER=%%A"
for /f "usebackq delims=" %%A in (`go run ./cmd/versiondump agent`) do set "AGENT_VER=%%A"

if "%SERVER_VER%"=="" (
    echo [ОШИБКА] Не удалось получить версию сервера.
    pause
    exit /b 1
)
if "%AGENT_VER%"=="" (
    echo [ОШИБКА] Не удалось получить версию агента.
    pause
    exit /b 1
)
echo Версия сервера: %SERVER_VER%
echo Версия агента:  %AGENT_VER%
echo.

REM --- 3. Установщик агента → dist\downloads ---
echo [1/3] Сборка клиентского инсталлятора (Агент %AGENT_VER%)...
%ISCC% /DMyAppVersion=%AGENT_VER% installer\setup-agent.iss
if errorlevel 1 (
    echo [ОШИБКА] Не удалось собрать setup-agent.iss
    pause
    exit /b 1
)

REM --- 4. Серверный инсталлятор ---
echo [2/3] Сборка серверного инсталлятора (%SERVER_VER%)...
%ISCC% /DMyAppVersion=%SERVER_VER% installer\setup-server.iss
if errorlevel 1 (
    echo [ОШИБКА] Не удалось собрать setup-server.iss
    pause
    exit /b 1
)

REM --- 5. Архив обновления (exe + web, с версией в имени) ---
echo [3/3] Сборка архива обновления...
call build-update.bat
if errorlevel 1 (
    echo [ОШИБКА] build-update.bat не удался.
    pause
    exit /b 1
)

echo.
echo === Готово ===
echo Серверный инсталлятор: dist\ProjectManager-Server-Setup.exe
echo Клиентский инсталлятор: dist\downloads\ProjectManager-Agent-Setup.exe
echo Архив обновления: pm-update-%SERVER_VER%.zip
echo.
pause