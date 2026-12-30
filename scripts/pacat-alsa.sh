#!/bin/sh
# Замена pacat/parec поверх ALSA для sipcli4hid
case "${0##*/}" in
  parec) cmd=arecord ;;
  *)     cmd=aplay ;;
esac
rate=8000
dev=default
for a in "$@"; do
  case "$a" in
    --rate=*)   rate="${a#*=}" ;;
    --device=*) dev="${a#*=}" ;;
  esac
done
exec "$cmd" -q -D "$dev" -t raw -f S16_LE -c 1 -r "$rate" \
  --period-time=20000 --buffer-time=80000
