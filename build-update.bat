@echo off
chcp 65001 >nul
setlocal EnableDelayedExpansion

cd /d "%~dp0"

echo.
echo === Сборка обновления сервера (exe + web) ===
echo.

if not exist "go.mod" (
    echo [ОШИБКА] go.mod не найден. Запустите скрипт из корня проекта.
    pause
    exit /b 1
)

REM --- Версия из .env.production, иначе из .env, иначе аргумент ---
set "VER="
if exist ".env.production" (
    for /f "usebackq tokens=1,* delims==" %%A in (".env.production") do (
        if /I "%%A"=="PM_SERVER_VERSION" set "VER=%%B"
    )
)
if "%VER%"=="" if exist ".env" (
    for /f "usebackq tokens=1,* delims==" %%A in (".env") do (
        if /I "%%A"=="PM_SERVER_VERSION" set "VER=%%B"
    )
)
if not "%~1"=="" set "VER=%~1"
if "%VER%"=="" (
    echo [ОШИБКА] Не задана PM_SERVER_VERSION в .env.production / .env
    pause
    exit /b 1
)

echo Версия сервера: %VER%
echo.

REM --- Чистим папку dist-update ---
echo [1/5] Очистка dist-update...
if exist dist-update rmdir /S /Q dist-update
mkdir dist-update

REM --- Собираем только службу ---
echo [2/5] Сборка project-manager.exe...
set CGO_ENABLED=1
go build -a -ldflags "-H=windowsgui -X main.AppVersion=%VER%" -o dist-update\project-manager.exe .\cmd\app
if errorlevel 1 (
    echo [ОШИБКА] Сборка службы не удалась.
    pause
    exit /b 1
)

REM --- Копируем web ---
echo [3/5] Копирование web...
if exist web (
    xcopy /E /I /Y /Q web dist-update\web >nul
) else (
    echo [ОШИБКА] Папка web не найдена.
    pause
    exit /b 1
)

REM --- Создаём zip с версией в имени ---
set "ARCHIVE=pm-update-%VER%.zip"
echo [4/5] Упаковка %ARCHIVE%...
if exist "%ARCHIVE%" del /F /Q "%ARCHIVE%"
powershell -NoProfile -Command "Compress-Archive -Path 'dist-update\*' -DestinationPath '%ARCHIVE%' -Force"
if errorlevel 1 (
    echo [ОШИБКА] Не удалось создать архив.
    pause
    exit /b 1
)

REM --- Удаляем промежуточную папку ---
echo [5/5] Удаление dist-update...
rmdir /S /Q dist-update

echo.
echo === Готово ===
echo Архив: %ARCHIVE%  (project-manager.exe + web\)
echo.
pause