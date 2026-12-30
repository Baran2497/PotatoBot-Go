@echo off
rem Used by install.bat and start.bat: finds the installed tools, for this window only.
if not defined MSYS2_DIR set "MSYS2_DIR=C:\msys64"
rem Always start from the original PATH, so running this again doesn't make it longer
if not defined POTATOBOT_PATH set "POTATOBOT_PATH=%PATH%"
set "PATH=%CD%\.deps\bin;%MSYS2_DIR%\ucrt64\bin;%LOCALAPPDATA%\Microsoft\WinGet\Links;%ProgramFiles%\WinGet\Links;%ProgramFiles%\Go\bin;%ProgramFiles(x86)%\cloudflared;%POTATOBOT_PATH%;%CD%\.deps\go\bin"
rem Programs winget just installed aren't in this window's PATH yet: add their folders
for /f "usebackq delims=" %%P in (`powershell -NoProfile -Command "$all=[Environment]::GetEnvironmentVariable('Path','User') + ';' + [Environment]::GetEnvironmentVariable('Path','Machine'); ($all.Split(';') -match 'WinGet|cloudflared|\\Go\\') -join ';'"`) do set "PATH=%%P;%PATH%"
set "PKG_CONFIG_PATH=%CD%\.deps\lib\pkgconfig;%MSYS2_DIR%\ucrt64\lib\pkgconfig"
set "CGO_ENABLED=1"
set "CC=gcc"
exit /b 0
