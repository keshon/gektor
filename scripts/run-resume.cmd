@echo off
setlocal

REM List saved sessions, or resume one.
REM
REM   run-resume.cmd              list .gektor\sessions (newest first)
REM   run-resume.cmd 20261016-... resume that session id
REM   run-resume.cmd path\to\dir resume a session directory or state file
REM
REM Extra flags pass through when resuming (e.g. -answer "text" for a run
REM that paused on ask_user). The id form resolves under "%STATE_ROOT%\sessions".

set "STATE_ROOT=.gektor"
if defined USERPROFILE set "STATE_ROOT=%USERPROFILE%\.gektor"

if "%~1"=="" goto :list

set "RESUME=%~1"
if exist "%RESUME%" goto :resume
set "RESUME=%STATE_ROOT%\sessions\%~1"
if exist "%RESUME%" goto :resume

echo ERROR: no session directory or state file at "%~1"
echo and no session id "%~1" under "%STATE_ROOT%\sessions".
echo Run run-resume.cmd without arguments to list saved sessions.
exit /b 1

:resume
call "%~dp0ensure-build.cmd"
if errorlevel 1 exit /b %errorlevel%

"%~dp0..\gektor.exe" -resume "%RESUME%" %2 %3 %4 %5 %6 %7 %8 %9
exit /b %errorlevel%

:list
if not exist "%STATE_ROOT%\sessions" (
    echo No saved sessions: "%STATE_ROOT%\sessions" does not exist.
    echo Run a task first with run-task.cmd or the TUI.
    exit /b 0
)

echo Saved sessions in "%STATE_ROOT%\sessions" (newest first):
dir /b /o:-d "%STATE_ROOT%\sessions"
exit /b 0
