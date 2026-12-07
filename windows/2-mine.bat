@echo off
rem TecnoCoin miner for a home PC.
rem
rem   2-mine.bat         mine on the real test network. Edit ADDRESS below first (SEED is already set).
rem   2-mine.bat test    local-only test. Private chain on this PC, no network, no seed needed.
rem                      It mines a few blocks in a minute or two and then stops. Needs a T address.
rem
rem Put your own T address in ADDRESS (from 3-wallet.bat, command: address).
rem Never put a seed phrase or password in this file.
setlocal EnableDelayedExpansion
cd /d "%~dp0"
if not defined ADDRESS set ADDRESS=PUT_YOUR_T_ADDRESS_HERE
if not defined SEED set SEED=51.21.44.144:22580
if not defined THREADS set THREADS=1
if not defined TESTBLOCKS set TESTBLOCKS=3
if "%ADDRESS%"=="PUT_YOUR_T_ADDRESS_HERE" (
  echo Edit 2-mine.bat and set ADDRESS to your own T address first.
  goto :fail
)
if not exist tecnocoind.exe (
  echo tecnocoind.exe is not in this folder. Unzip the whole package first.
  goto :fail
)
where curl >nul 2>nul
if errorlevel 1 (
  echo curl.exe was not found. It ships with Windows 10 version 1803 and newer.
  goto :fail
)
if /i "%~1"=="test" goto :localtest

rem ---------------- real network ----------------
set RPC=22581
set DATA=%~dp0data
if not exist "%DATA%" mkdir "%DATA%"
call :rpcup
if errorlevel 1 (
  echo Starting the node...
  start "TecnoCoin node" /min tecnocoind.exe --data-dir "%DATA%" --p2p-bind-ip 0.0.0.0 --p2p-bind-port 22580 --rpc-bind-ip 127.0.0.1 --rpc-bind-port 22581 --zmq-rpc-bind-port 22582 --no-igd --hide-my-port --add-peer %SEED% --non-interactive
  call :waitrpc 60
  if errorlevel 1 goto :fail
) else (
  echo A node is already running on this PC, using it.
)
call :writejson
echo Asking the node to mine with %THREADS% thread^(s^). The node must finish syncing first,
echo so this retries for up to 30 minutes.
set /a tries=0
:realretry
curl -s -m 10 -X POST http://127.0.0.1:%RPC%/start_mining -H "Content-Type: application/json" -d "@%DATA%\mine.json" | findstr /c:"OK" >nul
if not errorlevel 1 goto :realok
set /a tries+=1
if !tries! GEQ 120 (
  echo The node never accepted mining. It is probably not synced yet, check the node window.
  goto :fail
)
echo Not ready yet ^(node still syncing or has no peers^). Retrying in 15 seconds...
ping -n 16 127.0.0.1 >nul
goto :realretry
:realok
echo Mining started with %THREADS% thread^(s^). Keep the minimised node window open.
echo A weak PC mines slowly. That is normal. Close the node window to stop.
if not defined NOPAUSE pause
exit /b 0

rem ---------------- local test ----------------
:localtest
set RPC=22681
set DATA=%~dp0data-localtest
if not exist "%DATA%" mkdir "%DATA%"
echo Local test: private chain in %DATA%, nothing touches the network.
call :rpcup
if not errorlevel 1 (
  echo A local test node is already running on port %RPC%. Close it first.
  goto :fail
)
start "TecnoCoin local test node" /min tecnocoind.exe --data-dir "%DATA%" --p2p-bind-ip 127.0.0.1 --p2p-bind-port 22680 --rpc-bind-ip 127.0.0.1 --rpc-bind-port 22681 --zmq-rpc-bind-port 22682 --no-igd --offline --allow-local-ip --disable-dns-checkpoints --fixed-difficulty 10 --non-interactive --log-file "%DATA%\node.log"
call :waitrpc 60
if errorlevel 1 goto :fail
call :writejson
call :height
set START=!H!
set /a GOAL=START+TESTBLOCKS
echo Start height %START%, goal %GOAL% ^(%TESTBLOCKS% blocks^).
curl -s -m 20 -X POST http://127.0.0.1:%RPC%/start_mining -H "Content-Type: application/json" -d "@%DATA%\mine.json" | findstr /c:"OK" >nul
if errorlevel 1 (
  echo The node refused start_mining. Last node log lines:
  if exist "%DATA%\node.log" powershell -NoProfile -Command "Get-Content -Tail 20 '%DATA%\node.log'"
  goto :failstop
)
echo Mining started. The first block can take a minute while RandomX warms up.
set /a tries=0
:testloop
call :height
echo height !H! ^(waiting for !GOAL!^)
if !H! GEQ !GOAL! goto :testok
set /a tries+=1
if !tries! GEQ 100 (
  echo No result after about 5 minutes. mining_status:
  curl -s -m 10 -X POST http://127.0.0.1:%RPC%/mining_status
  if exist "%DATA%\node.log" powershell -NoProfile -Command "Get-Content -Tail 20 '%DATA%\node.log'"
  goto :failstop
)
ping -n 4 127.0.0.1 >nul
goto :testloop
:testok
curl -s -m 10 -X POST http://127.0.0.1:%RPC%/stop_mining >nul
call :stopnode
echo.
echo LOCAL TEST PASSED: mined blocks up to height !H!. You can delete the data-localtest folder.
if not defined NOPAUSE pause
exit /b 0
:failstop
curl -s -m 10 -X POST http://127.0.0.1:%RPC%/stop_mining >nul
call :stopnode
:fail
echo.
echo FAILED.
if not defined NOPAUSE pause
exit /b 1

rem ---------------- helpers ----------------
:rpcup
curl -s -m 3 http://127.0.0.1:%RPC%/get_height | findstr /c:"height" >nul
exit /b %errorlevel%
:waitrpc
set /a w=0
:waitloop
call :rpcup
if not errorlevel 1 exit /b 0
set /a w+=2
if !w! GEQ %1 (
  echo The node did not start within %1 seconds.
  exit /b 1
)
ping -n 3 127.0.0.1 >nul
goto :waitloop
:writejson
> "%DATA%\mine.json" echo {"do_background_mining":false,"ignore_battery":true,"miner_address":"%ADDRESS%","threads_count":%THREADS%}
exit /b 0
:height
set H=0
for /f "tokens=2 delims=:," %%a in ('curl -s -m 5 http://127.0.0.1:%RPC%/get_height ^| findstr /c:"height"') do set /a H=%%a
exit /b 0
:stopnode
curl -s -m 10 -X POST http://127.0.0.1:%RPC%/stop_daemon >nul
ping -n 6 127.0.0.1 >nul
exit /b 0
