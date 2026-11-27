#!/usr/bin/env bash
# Runs the launcher's lab tests (lab_test.go) against a disposable container
# with systemd and sshd, then removes it. Needs docker. Usage, from the
# repository root:
#   WORK=$(mktemp -d) internal/adapters/launcher/testdata/lab/run.sh
set -u
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../../../.." && pwd)
work=${WORK:?set WORK to a scratch directory}
NAME=nxgans-launcher-lab
PORT=${PORT:-2223}

mkdir -p "$work"
[ -f "$work/lab_key" ] || ssh-keygen -q -t ed25519 -N '' -f "$work/lab_key"
cp "$here/Containerfile" "$work/"
docker build -q -t $NAME ${BASE:+--build-arg BASE=$BASE} -f "$work/Containerfile" "$work" >/dev/null || exit 1
docker rm -f $NAME >/dev/null 2>&1
# No --privileged: a private cgroup namespace, with only the container's own
# cgroup remounted read-write, which systemd needs as PID 1.
docker run -d --name $NAME --hostname launcher-lab --cgroupns=private --cap-add SYS_ADMIN \
  --security-opt seccomp=unconfined -e container=docker --tmpfs /run --tmpfs /run/lock --tmpfs /tmp \
  -p 127.0.0.1:$PORT:22 --entrypoint sh $NAME -c 'mount -o remount,rw /sys/fs/cgroup && exec /sbin/init' >/dev/null || exit 1
trap 'docker rm -f $NAME >/dev/null 2>&1; echo "cleanup: containers left=$(docker ps -aq -f name=^$NAME$ | wc -l)"' EXIT

for _ in $(seq 1 30); do
  docker exec $NAME systemctl is-active -q sshd 2>/dev/null && break; sleep 1
done
docker exec $NAME systemctl is-active -q sshd 2>/dev/null || { echo "lab did not boot"; exit 1; }
ssh-keyscan -q -p "$PORT" 127.0.0.1 > "$work/known_hosts" 2>/dev/null
(cd "$repo" && CGO_ENABLED=0 GOOS=linux GOARCH=$(go env GOARCH) go build -ldflags "-X github.com/NexuraGrid/nxgans/internal/cli.Version=lab" -o "$work/nxgans" ./cmd/nxgans) || exit 1

cd "$repo" && NXGANS_LAB_PORT=$PORT NXGANS_LAB_KEY="$work/lab_key" NXGANS_LAB_KNOWN_HOSTS="$work/known_hosts" \
  NXGANS_LAB_RUNNER="$work/nxgans" NXGANS_LAB_SH="docker exec $NAME" \
  go test -count=1 -tags lab -run '^TestLab' -v ./internal/adapters/launcher/
