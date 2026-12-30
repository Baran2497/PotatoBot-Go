@echo off
rem Starts the bot and its dashboard on Windows - double-click it, or run start.bat
rem Rebuilds if the code changed, and restarts the bot if it crashes. Ctrl+C to stop.
setlocal
cd /d "%~dp0"
chcp 65001 >nul
title PotatoBot

call scripts\windows-env.bat
where go >nul 2>&1
if errorlevel 1 goto install
where gcc >nul 2>&1
if errorlevel 1 goto install
if exist .deps\lib\pkgconfig\dave.pc goto build

:install
echo The bot isn't installed yet, running install.bat first...
call install.bat
if errorlevel 1 exit /b 1
call scripts\windows-env.bat

:build
if not exist .deps\bin mkdir .deps\bin
set "CGO_ENABLED=0"
go build -o .deps\bin\potatobot-gui.exe ./launcher
if not errorlevel 1 goto run
echo Build failed.
if not exist .deps\bin\potatobot-gui.exe goto end
echo Starting the previous build.

:run
set "CGO_ENABLED="
.deps\bin\potatobot-gui.exe -start
echo The bot stopped.
:end
pause
