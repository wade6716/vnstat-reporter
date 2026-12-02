#!/bin/sh
set -eu

# Optional self-contained mode: start vnstatd inside the container when no host vnstatd is used.
if [ "${START_VNSTATD:-false}" = "true" ] || [ "${START_VNSTATD:-false}" = "1" ]; then
    mkdir -p /var/lib/vnstat
    # Ensure configured interfaces exist in vnstat database
    OLD_IFS="$IFS"
    IFS=','
    for iface in ${TRAFFIC_INTERFACE:-eth0}; do
        iface_trimmed=$(echo "$iface" | tr -d ' ')
        if [ -n "$iface_trimmed" ]; then
            vnstat --add -i "$iface_trimmed" >/dev/null 2>&1 || true
        fi
    done
    IFS="$OLD_IFS"

    vnstatd -d
    sleep 1
fi

exec vnstat-reporter "$@"
