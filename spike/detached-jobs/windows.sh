#!/usr/bin/env bash
# Spike: does a job launched over Windows OpenSSH survive an abrupt drop of that session?
# Harmless jobs only append timestamps under C:\ProgramData\nxgans-spike\<run>.
#   W1: one-shot Scheduled Task as SYSTEM   W2: Start-Process (control)   W3: WMI Win32_Process.Create
set -u
HOST=${HOST:?set HOST=user@address}
DUR=${DUR:-60}
RID=$(date +%s)
ps_enc() { printf '%s' "$1" | iconv -t UTF-16LE | base64 -w0; }
run_ps() { ssh -o BatchMode=yes "$HOST" "powershell -NoProfile -NonInteractive -EncodedCommand $(ps_enc "$1")"; }

launch=$(cat <<EOF
\$ErrorActionPreference = 'Stop'
\$base = "C:\\ProgramData\\nxgans-spike\\$RID"
New-Item -ItemType Directory -Force \$base | Out-Null
@'
param(\$name)
\$d = Join-Path \$PSScriptRoot \$name
New-Item -ItemType Directory -Force \$d | Out-Null
\$PID | Set-Content "\$d\\pid"
for (\$i = 0; \$i -lt $DUR; \$i++) { Get-Date -Format HH:mm:ss | Add-Content "\$d\\ticks"; Start-Sleep 1 }
'done' | Set-Content "\$d\\status"
'@ | Set-Content "\$base\\job.ps1"
\$cmd = "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File \$base\\job.ps1"

\$action = New-ScheduledTaskAction -Execute powershell.exe -Argument "\$cmd W1"
\$principal = New-ScheduledTaskPrincipal -UserId SYSTEM -LogonType ServiceAccount -RunLevel Highest
\$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Minutes 5) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName "nxgans-spike-$RID-W1" -Action \$action -Principal \$principal -Settings \$settings | Out-Null
Start-ScheduledTask -TaskName "nxgans-spike-$RID-W1"

Start-Process powershell.exe -ArgumentList "\$cmd W2"
Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{ CommandLine = "powershell.exe \$cmd W3" } | Out-Null
'launched'
Start-Sleep 600
EOF
)

echo "run=$RID host=$HOST dur=${DUR}s"
run_ps "$launch" &
SSH_PID=$!
sleep 15
echo "killing ssh client (pid $SSH_PID) with SIGKILL"
kill -9 "$SSH_PID"
sleep $((DUR + 20))

run_ps "$(cat <<EOF
\$base = "C:\\ProgramData\\nxgans-spike\\$RID"
foreach (\$v in 'W1','W2','W3') {
  \$d = Join-Path \$base \$v
  \$t = if (Test-Path "\$d\\ticks") { (Get-Content "\$d\\ticks").Count } else { 0 }
  \$s = if (Test-Path "\$d\\status") { Get-Content "\$d\\status" } else { 'none' }
  "\$v ticks=\$t status=\$s"
}
Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object { \$_.CommandLine -like "*nxgans-spike\\$RID*" } | ForEach-Object { Stop-Process -Id \$_.ProcessId -Force }
Unregister-ScheduledTask -TaskName "nxgans-spike-$RID-W1" -Confirm:\$false -ErrorAction SilentlyContinue
Start-Sleep 1
Remove-Item -Recurse -Force \$base -ErrorAction SilentlyContinue
if (-not (Get-ChildItem C:\\ProgramData\\nxgans-spike -ErrorAction SilentlyContinue)) { Remove-Item C:\\ProgramData\\nxgans-spike -Force -ErrorAction SilentlyContinue }
\$procs = @(Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object { \$_.CommandLine -like "*nxgans-spike*" }).Count
\$tasks = @(Get-ScheduledTask -TaskName 'nxgans-spike-*' -ErrorAction SilentlyContinue).Count
"cleanup: procs=\$procs tasks=\$tasks dir=\$(if (Test-Path C:\\ProgramData\\nxgans-spike) {'left'} else {'gone'})"
EOF
)" | tr -d '\r'
