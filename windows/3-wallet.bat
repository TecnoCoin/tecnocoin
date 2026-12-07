@echo off
rem Opens your existing wallet against the local node.
setlocal
cd /d "%~dp0"
if not exist tecnocoin-wallet-cli.exe (
  echo tecnocoin-wallet-cli.exe is not in this folder.
  pause
  exit /b 1
)
tecnocoin-wallet-cli.exe --wallet-file "%~dp0mywallet" --daemon-address 127.0.0.1:22581
pause
