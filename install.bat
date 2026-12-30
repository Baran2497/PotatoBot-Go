@echo off
rem PotatoBot installer for Windows (64-bit) - double-click it, or run install.bat
rem Installs Go, the music tools, a C compiler and Discord's voice library, then builds the bot.
setlocal
cd /d "%~dp0"
chcp 65001 >nul
title PotatoBot installer

set "DAVE_URL=https://github.com/discord/libdave/releases/download/v1.1.0/cpp/libdave-Windows-X64-boringssl.zip"
set "DAVE_SHA256=fe54cffcfd948e75b49b0858def30ff1de069803c23fcf19893a069dc3248697"
set "ERR="

echo.
echo === PotatoBot installer ===
if not exist go.mod (
  set "ERR=Extract the whole ZIP first, then run install.bat from the extracted folder."
  goto fail
)
if /i not "%PROCESSOR_ARCHITECTURE%"=="AMD64" (
  set "ERR=PotatoBot needs 64-bit Windows on an Intel or AMD processor."
  goto fail
)
where winget >nul 2>&1
if errorlevel 1 (
  set "ERR=winget is missing. Install 'App Installer' from the Microsoft Store, then run this again."
  goto fail
)

echo.
echo [1/5] Go and the music tools (Windows may ask for permission)
call scripts\windows-env.bat
call :tool go GoLang.Go
call :tool ffmpeg yt-dlp.FFmpeg
call :tool deno DenoLand.Deno
call :tool yt-dlp yt-dlp.yt-dlp
call :tool cloudflared Cloudflare.cloudflared
rem YouTube changes often; newer yt-dlp keeps up
winget upgrade --id yt-dlp.yt-dlp -e --source winget --silent --skip-dependencies --accept-package-agreements --accept-source-agreements >nul 2>&1

echo.
echo [2/5] C compiler and Opus (MSYS2, a big download)
if not exist "%MSYS2_DIR%\usr\bin\bash.exe" call :winget MSYS2.MSYS2
if not exist "%MSYS2_DIR%\usr\bin\bash.exe" (
  set "ERR=MSYS2 isn't in %MSYS2_DIR%. If you have it somewhere else, set MSYS2_DIR to that folder."
  goto fail
)
set "PKGS=mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-pkgconf mingw-w64-ucrt-x86_64-opus"
"%MSYS2_DIR%\usr\bin\bash.exe" -lc "pacman -S --needed --noconfirm %PKGS% || pacman -Sy --needed --noconfirm %PKGS%"
if errorlevel 1 (
  set "ERR=Could not install the C compiler. Check your internet connection and run this again."
  goto fail
)

call scripts\windows-env.bat
for %%T in (go ffmpeg yt-dlp gcc pkg-config) do (
  where %%T >nul 2>&1
  if errorlevel 1 (
    set "ERR=%%T didn't install correctly. Restart your PC and run install.bat again."
    goto fail
  )
)
where cloudflared >nul 2>&1
if errorlevel 1 echo   Note: without cloudflared the dashboard only works on this PC.

echo.
echo [3/5] Discord voice encryption (libdave)
if exist .deps\lib\pkgconfig\dave.pc (
  echo   already installed
) else (
  call :libdave
  if errorlevel 1 (
    set "ERR=Could not download libdave, or the file was damaged. Run this again."
    goto fail
  )
)

echo.
echo [4/5] Building PotatoBot (the first time takes a few minutes)
go build -tags nolibopusfile -trimpath -ldflags "-s -w" -o potatobot.exe .
if errorlevel 1 (
  set "ERR=Build failed, see the messages above. If the bot is running, stop it first."
  goto fail
)

echo.
echo [5/5] Self-tests
go test -tags nolibopusfile .
if errorlevel 1 echo   Some self-tests failed. Please report the messages above on GitHub.

if not exist config.json copy config.example.json config.json >nul

echo.
echo === Done! ===
echo   1. Open config.json with Notepad. Put in your bot TOKEN and your Discord user id (OWNER_ID).
echo   2. In the Discord Developer Portal, turn ON Message Content Intent and Server Members Intent.
echo   3. Double-click start.bat
echo.
if not defined POTATOBOT_GUI pause
exit /b 0

:tool
where %1 >nul 2>&1
if not errorlevel 1 (
  echo   %1 found
  exit /b 0
)
call :winget %2
exit /b 0

:winget
echo   installing %1 ...
rem Skip dependencies: yt-dlp's would install ffmpeg a second time, which breaks it.
rem (An old winget doesn't know that option, so try without it if this fails.)
winget install --id %1 -e --source winget --silent --skip-dependencies --accept-package-agreements --accept-source-agreements
if errorlevel 1 winget install --id %1 -e --source winget --silent --accept-package-agreements --accept-source-agreements
exit /b 0

:libdave
if not exist .deps\lib\pkgconfig mkdir .deps\lib\pkgconfig
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; [Net.ServicePointManager]::SecurityProtocol='Tls12'; Invoke-WebRequest -UseBasicParsing $env:DAVE_URL -OutFile .deps\libdave.zip; if ((Get-FileHash .deps\libdave.zip -Algorithm SHA256).Hash -ne $env:DAVE_SHA256) { throw 'wrong checksum' }; Expand-Archive .deps\libdave.zip .deps -Force"
if errorlevel 1 exit /b 1
rem the name every MinGW linker looks for first
copy /y .deps\lib\libdave.lib .deps\lib\libdave.dll.a >nul
if errorlevel 1 exit /b 1
copy /y scripts\dave-windows.pc .deps\lib\pkgconfig\dave.pc >nul
if errorlevel 1 exit /b 1
del .deps\libdave.zip
exit /b 0

:fail
echo.
echo   ERROR: %ERR%
echo.
if not defined POTATOBOT_GUI pause
exit /b 1
