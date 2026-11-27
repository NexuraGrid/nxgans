#!/bin/bash
# Harmless spike job: one timestamp per second for DUR seconds into /var/tmp/spike/<name>.
d="/var/tmp/spike/$1"; mkdir -p "$d"; echo $$ > "$d/pid"; id -un > "$d/user"
trap 'echo TERM >> "$d/signals"; exit 143' TERM
trap 'echo HUP >> "$d/signals"; exit 129' HUP
for i in $(seq 1 "${2:-60}"); do date +%T >> "$d/ticks"; sleep 1; done
echo done > "$d/status"
