@echo off
rem Used by install.bat and start.bat: finds the installed tools, for this window only.
if not defined MSYS2_DIR set "MSYS2_DIR=C:\msys64"
rem Programs winget just installed aren't in this window's PATH yet, so read it again.
rem Every folder is kept only once: Windows can't handle a very long PATH.
for /f "usebackq delims=" %%P in (`powershell -NoProfile -Command "$e=[Environment]; $first=@(($PWD.Path + '\.deps\bin'), ($env:MSYS2_DIR + '\ucrt64\bin')); $last=@(($env:LOCALAPPDATA + '\Microsoft\WinGet\Links'), ($env:ProgramFiles + '\Go\bin')); $all=$first + $env:Path.Split(';') + $e::GetEnvironmentVariable('Path','Machine').Split(';') + ([string]$e::GetEnvironmentVariable('Path','User')).Split(';') + $last; ($all | Where-Object { $_ } | Select-Object -Unique) -join ';'"`) do set "PATH=%%P"
set "PKG_CONFIG_PATH=%CD%\.deps\lib\pkgconfig;%MSYS2_DIR%\ucrt64\lib\pkgconfig"
set "CGO_ENABLED=1"
set "CC=gcc"
exit /b 0
