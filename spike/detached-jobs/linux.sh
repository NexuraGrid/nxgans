#!/usr/bin/env bash
# Spike: does a job launched over SSH survive an abrupt drop of that SSH session?
# Launches three harmless jobs (they only append timestamps under ~/.nxgans-spike),
# kills the local ssh client with SIGKILL, reconnects and reports, then cleans up.
#   A: setsid nohup            B: systemd-run --user (transient)   C: plain & (control)
set -u
HOST=${HOST:-sshhouse}
DUR=${DUR:-60}
RID=$(date +%s)
BASE='$HOME/.nxgans-spike/'"$RID"

launch=$(cat <<EOF
set -u
base=$BASE; mkdir -p "\$base"
cat > "\$base/job.sh" <<'J'
#!/bin/bash
d="\$(dirname "\$0")/\$1"; mkdir -p "\$d"; echo \$\$ > "\$d/pid"
trap 'echo TERM >> "\$d/signals"; exit 143' TERM
trap 'echo HUP >> "\$d/signals"; exit 129' HUP
for i in \$(seq 1 $DUR); do date +%T >> "\$d/ticks"; sleep 1; done
echo done > "\$d/status"
J
echo "sessions_before=\$(loginctl list-sessions --no-legend | awk -v u="\$USER" '\$3==u' | wc -l)"
echo "user_manager=\$(systemctl is-active user@\$(id -u).service)"
setsid nohup bash "\$base/job.sh" A </dev/null >/dev/null 2>&1 &
systemd-run --user --collect --quiet --unit=nxgans-spike-$RID-B -p RuntimeMaxSec=$((DUR + 60)) bash "\$base/job.sh" B
bash "\$base/job.sh" C </dev/null >/dev/null 2>&1 &
echo launched
sleep 600
EOF
)

echo "run=$RID host=$HOST dur=${DUR}s"
ssh -o BatchMode=yes "$HOST" 'bash -s' <<<"$launch" &
SSH_PID=$!
sleep 12
echo "killing ssh client (pid $SSH_PID) with SIGKILL"
kill -9 "$SSH_PID"
sleep $((DUR + 20))

ssh -o BatchMode=yes "$HOST" 'bash -s' <<EOF
base=$BASE
for v in A B C; do
  d="\$base/\$v"
  printf '%s ticks=%s status=%s signals=%s\n' "\$v" "\$(wc -l < "\$d/ticks" 2>/dev/null || echo 0)" \
    "\$(cat "\$d/status" 2>/dev/null || echo none)" "\$(tr '\n' ',' < "\$d/signals" 2>/dev/null)"
done
systemctl --user stop nxgans-spike-$RID-B.service 2>/dev/null
pkill -f "\$base/job.sh" 2>/dev/null
rm -rf "\$base"; rmdir "\$HOME/.nxgans-spike" 2>/dev/null
echo "cleanup: procs=\$(pgrep -fc "nxgans-spike/$RID" || true) units=\$(systemctl --user list-units --all --no-legend 'nxgans-spike-*' | wc -l) dir=\$(test -e "\$base" && echo left || echo gone)"
EOF
