@echo off
rem TecnoCoin node for a home PC. Keep this window open while the node runs.
rem SEED is the published seed node (ip:port). Change it only if a new seed is announced.
setlocal
cd /d "%~dp0"
set SEED=51.21.44.144:22580
if not exist tecnocoind.exe (
  echo tecnocoind.exe is not in this folder. Unzip the whole package first.
  pause
  exit /b 1
)
if not exist "%~dp0data" mkdir "%~dp0data"
echo.
echo Starting the TecnoCoin node. Leave this window open.
echo Data folder: %~dp0data
echo Seed peer  : %SEED%
echo Stop the node with Ctrl+C or by closing this window.
echo.
tecnocoind.exe --data-dir "%~dp0data" --p2p-bind-ip 0.0.0.0 --p2p-bind-port 22580 --rpc-bind-ip 127.0.0.1 --rpc-bind-port 22581 --zmq-rpc-bind-port 22582 --no-igd --hide-my-port --add-peer %SEED% --non-interactive
echo.
echo The node stopped.
pause
