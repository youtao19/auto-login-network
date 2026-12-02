@echo off
setlocal
cd /d "%~dp0"
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64

echo Building auto-login-network.exe (windowless tray app)...
go build -trimpath -ldflags="-s -w -H windowsgui" -o auto-login-network.exe .
if errorlevel 1 (
    echo [ERROR] Build failed. Make sure Go 1.21+ is installed.
    exit /b 1
)
echo [OK] Output: %~dp0auto-login-network.exe
endlocal
