#!/usr/bin/env bash
# Spike in a disposable container (systemd, sshd, KillUserProcesses=yes):
#   R  admin:    sudo systemd-run (system unit, become password used once at launch)
#   L  lingered: systemd-run --user, linger on
#   P  plain:    systemd-run --user, no linger              (expected to die)
#   N  plain:    setsid nohup (control)                     (expected to die)
# All SSH clients are killed with SIGKILL; the container is removed at the end.
set -u
here=$(cd "$(dirname "$0")" && pwd)
work=${WORK:?set WORK to a scratch directory}
DUR=${DUR:-60}
NAME=nxgans-spike-lab
PORT=${PORT:-2222}

mkdir -p "$work"
[ -f "$work/spike_key" ] || ssh-keygen -q -t ed25519 -N '' -f "$work/spike_key"
cp "$here/container/Containerfile" "$here/container/job.sh" "$work/"
docker build -q -t $NAME -f "$work/Containerfile" "$work" >/dev/null || exit 1
docker rm -f $NAME >/dev/null 2>&1
# No --privileged: the container gets its own cgroup namespace and remounts only that
# (its own subtree) read-write, which systemd needs as PID 1.
docker run -d --name $NAME --hostname spike-lab --cgroupns=private --cap-add SYS_ADMIN \
  --security-opt seccomp=unconfined -e container=docker --tmpfs /run --tmpfs /run/lock --tmpfs /tmp \
  -p 127.0.0.1:$PORT:22 --entrypoint sh $NAME -c 'mount -o remount,rw /sys/fs/cgroup && exec /sbin/init' >/dev/null || exit 1
trap 'docker rm -f $NAME >/dev/null 2>&1; echo "cleanup: containers left=$(docker ps -aq -f name=^$NAME$ | wc -l)"' EXIT

for i in $(seq 1 30); do
  docker exec $NAME systemctl is-active -q sshd 2>/dev/null && break; sleep 1
done
docker exec $NAME systemctl is-active -q sshd 2>/dev/null || { echo "lab did not boot"; exit 1; }
echo "lab: $(docker exec $NAME systemctl is-system-running 2>&1) linger=$(docker exec $NAME ls /var/lib/systemd/linger)"

S=(ssh -q -i "$work/spike_key" -p "$PORT" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null)
launch() { "${S[@]}" "$1@127.0.0.1" 'bash -s' <<<"$2"$'\necho launched-'"$1"$'\nsleep 600' & pids+=($!); }

pids=()
launch admin "echo spike | sudo -S -p '' systemd-run --collect --quiet --unit=spike-R -p RuntimeMaxSec=$((DUR + 60)) /usr/local/bin/spike-job R $DUR"
launch lingered "systemd-run --user --collect --quiet --unit=spike-L -p RuntimeMaxSec=$((DUR + 60)) /usr/local/bin/spike-job L $DUR"
launch plain "systemd-run --user --collect --quiet --unit=spike-P -p RuntimeMaxSec=$((DUR + 60)) /usr/local/bin/spike-job P $DUR
setsid nohup /usr/local/bin/spike-job N $DUR </dev/null >/dev/null 2>&1 &"
sleep 12
echo "sessions before drop: $(docker exec $NAME loginctl list-sessions --no-legend | wc -l)"
kill -9 "${pids[@]}"
echo "killed ${#pids[@]} ssh clients"
sleep $((DUR + 20))

echo "sessions after drop: $(docker exec $NAME loginctl list-sessions --no-legend | wc -l)"
docker exec $NAME bash -c 'for v in R L P N; do d=/var/tmp/spike/$v
  printf "%s user=%s ticks=%s status=%s signals=%s\n" $v "$(cat $d/user 2>/dev/null)" \
    "$(wc -l < $d/ticks 2>/dev/null || echo 0)" "$(cat $d/status 2>/dev/null || echo none)" \
    "$(tr "\n" , < $d/signals 2>/dev/null)"; done'
