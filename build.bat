@echo off
setlocal
cd /d "%~dp0"
if not exist bin mkdir bin
for /d %%D in (cmd\*) do (
    echo building %%~nxD.exe
    go build -ldflags "-s -w" -o bin\%%~nxD.exe .\cmd\%%~nxD || exit /b 1
)
echo done.
