@echo off
chcp 65001 >nul
setlocal EnableDelayedExpansion

cd /d "%~dp0"

echo.
echo === Сборка агента ===
echo.

if not exist "go.mod" (
    echo [ОШИБКА] go.mod не найден.
    pause
    exit /b 1
)

if not exist dist mkdir dist

echo Сборка pm-agent.exe...
set CGO_ENABLED=1
go build -a -ldflags "-H=windowsgui" -o dist\pm-agent.exe .\cmd\agent
if errorlevel 1 (
    echo [ОШИБКА] Сборка агента не удалась.
    pause
    exit /b 1
)

echo.
echo === Готово: dist\pm-agent.exe ===
echo.