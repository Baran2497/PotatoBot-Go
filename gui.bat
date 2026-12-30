@echo off
rem Opens the bot's dashboard in your browser - double-click it, or run gui.bat
rem Installs nothing outside this folder. If you don't have Go, it downloads a copy into .deps\go.
setlocal
cd /d "%~dp0"
chcp 65001 >nul
title PotatoBot - closing this window stops the bot
if not exist go.mod (
  set "ERR=Extract the whole ZIP first, then run gui.bat from the extracted folder."
  goto fail
)
set "GO_URL=https://go.dev/dl/go1.27.5.windows-amd64.zip"
set "GO_SHA256=d32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847"
set "PATH=%ProgramFiles%\Go\bin;%PATH%;%CD%\.deps\go\bin"

where go >nul 2>&1
if not errorlevel 1 goto open
echo First start: downloading Go (about 80 MB), this can take a few minutes...
if not exist .deps mkdir .deps
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; [Net.ServicePointManager]::SecurityProtocol='Tls12'; Invoke-WebRequest -UseBasicParsing $env:GO_URL -OutFile .deps\go.zip; if ((Get-FileHash .deps\go.zip -Algorithm SHA256).Hash -ne $env:GO_SHA256) { throw 'wrong checksum' }; Expand-Archive .deps\go.zip .deps -Force; Remove-Item .deps\go.zip"
if errorlevel 1 (
  set "ERR=Could not download Go. Check your internet connection and try again."
  goto fail
)

:open
echo Opening the dashboard...
if not exist .deps\bin mkdir .deps\bin
set "CGO_ENABLED=0"
go build -o .deps\bin\potatobot-gui.exe ./launcher
if errorlevel 1 (
  if exist data\gui_url if exist .deps\bin\potatobot-gui.exe goto run
  set "ERR=Could not start the dashboard, see the messages above."
  goto fail
)
:run
set "CGO_ENABLED="
.deps\bin\potatobot-gui.exe
if errorlevel 1 pause
exit /b 0

:fail
echo.
echo   ERROR: %ERR%
echo.
pause
exit /b 1
