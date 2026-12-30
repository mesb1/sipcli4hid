#!/bin/sh
# Замена ffmpeg для sipcli4hid -radio: только MP3
url=
rate=8000
while [ $# -gt 0 ]; do
  case "$1" in
    -i)  url="$2"; shift ;;
    -ar) rate="$2"; shift ;;
  esac
  shift
done
exec mpg123 -q -s -m -e s16 -r "$rate" "$url"
