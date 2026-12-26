@echo off
rem Used by install.bat and start.bat: finds the installed tools, for this window only.
if not defined MSYS2_DIR set "MSYS2_DIR=C:\msys64"
rem Programs winget just installed aren't in this window's PATH yet, so read it again
for /f "usebackq delims=" %%P in (`powershell -NoProfile -Command "[Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')"`) do set "PATH=%PATH%;%%P"
set "PATH=%CD%\.deps\bin;%MSYS2_DIR%\ucrt64\bin;%PATH%;%LOCALAPPDATA%\Microsoft\WinGet\Links;%ProgramFiles%\Go\bin"
set "PKG_CONFIG_PATH=%CD%\.deps\lib\pkgconfig;%MSYS2_DIR%\ucrt64\lib\pkgconfig"
set "CGO_ENABLED=1"
set "CC=gcc"
exit /b 0
