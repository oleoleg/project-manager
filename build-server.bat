@echo off
chcp 65001 >nul
setlocal EnableDelayedExpansion

cd /d "%~dp0"

echo.
echo === Сборка серверных бинарников (служба + трей) ===
echo.

if not exist "go.mod" (
    echo [ОШИБКА] go.mod не найден.
    pause
    exit /b 1
)

if not exist dist mkdir dist


echo [1/3] Копирование web...
if exist web (
    xcopy /E /I /Y /Q web dist\web >nul
) else (
    echo [ОШИБКА] Папка web не найдена.
    pause
    exit /b 1
)

echo [2/3] Сборка project-manager.exe (служба)...
set CGO_ENABLED=1
go build -a -ldflags "-H=windowsgui" -o dist\project-manager.exe .\cmd\app
if errorlevel 1 (
    echo [ОШИБКА] Сборка службы не удалась.
    pause
    exit /b 1
)

echo [3/3] Сборка project-manager-tray.exe (трей)...
go build -a -ldflags "-H=windowsgui" -o dist\project-manager-tray.exe .\cmd\tray
if errorlevel 1 (
    echo [ОШИБКА] Сборка трея не удалась.
    pause
    exit /b 1
)

echo.
echo === Готово: dist\project-manager.exe, dist\project-manager-tray.exe ===
echo.