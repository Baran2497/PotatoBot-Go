@echo off
rem Starts PotatoBot on Windows - double-click it, or run start.bat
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
echo PotatoBot isn't installed yet - running install.bat first...
call install.bat
if errorlevel 1 exit /b 1
call scripts\windows-env.bat

:build
go build -tags nolibopusfile -trimpath -ldflags "-s -w" -o potatobot.exe .
if not errorlevel 1 goto run
echo Build failed.
if not exist potatobot.exe goto end
echo Starting the previous build.

:run
potatobot.exe
set "CODE=%errorlevel%"
rem 0 = stopped normally, 78 = config problem (bad token, missing intents), -1073741510 = Ctrl+C
if "%CODE%"=="0" goto stopped
if "%CODE%"=="78" goto stopped
if "%CODE%"=="-1073741510" goto stopped
echo PotatoBot exited with code %CODE% - restarting in 5 seconds (Ctrl+C to cancel)
timeout /t 5 /nobreak >nul
goto run

:stopped
echo PotatoBot stopped.
:end
pause
