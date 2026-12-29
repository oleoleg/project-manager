@echo off
chcp 65001 >nul
setlocal EnableDelayedExpansion

cd /d "%~dp0"

echo.
echo === Сборка обновления сервера (exe + web) ===
echo.

if not exist "go.mod" (
    echo [ОШИБКА] go.mod не найден.
    pause
    exit /b 1
)

REM --- Если dist\project-manager.exe или dist\web нет — собираем сервер ---
if not exist "dist\project-manager.exe" (
    echo dist\project-manager.exe не найден — запускаю build-server.bat...
    call build-server.bat
    if errorlevel 1 (
        echo [ОШИБКА] build-server.bat не удался.
        pause
        exit /b 1
    )
)
if not exist "dist\web" (
    echo dist\web не найден — запускаю build-server.bat...
    call build-server.bat
    if errorlevel 1 (
        echo [ОШИБКА] build-server.bat не удался.
        pause
        exit /b 1
    )
)

REM --- Версия сервера ---
for /f "usebackq delims=" %%A in (`go run ./cmd/versiondump server`) do set "VER=%%A"
if "%VER%"=="" (
    echo [ОШИБКА] Не удалось получить версию сервера.
    pause
    exit /b 1
)
echo Версия сервера: %VER%
echo.

REM --- Чистим папку dist-update ---
echo [1/4] Очистка dist-update...
if exist dist-update rmdir /S /Q dist-update
mkdir dist-update

REM --- Копируем exe и web из dist ---
echo [2/4] Копирование exe и web...
copy /Y "dist\project-manager.exe" "dist-update\project-manager.exe" >nul
if errorlevel 1 (
    echo [ОШИБКА] Не удалось скопировать project-manager.exe.
    pause
    exit /b 1
)
xcopy /E /I /Y /Q "dist\web" "dist-update\web" >nul
if errorlevel 1 (
    echo [ОШИБКА] Не удалось скопировать web.
    pause
    exit /b 1
)

REM --- Упаковка ---
set "ARCHIVE=pm-update-%VER%.zip"
echo [3/4] Упаковка %ARCHIVE%...
if exist "%ARCHIVE%" del /F /Q "%ARCHIVE%"
tar -a -c -f "%ARCHIVE%" -C dist-update .
if errorlevel 1 (
    echo [ОШИБКА] Не удалось создать архив.
    pause
    exit /b 1
)

REM --- Удаляем промежуточную папку ---
echo [4/4] Удаление dist-update...
rmdir /S /Q dist-update

echo.
echo === Готово ===
echo Архив: %ARCHIVE%  (project-manager.exe + web\)
echo.