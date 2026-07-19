#!/bin/sh
set -eu

log_path="${LOG_PATH:-/logs}"

emit_notice() {
  printf '[%s] [info] %s\n' "$(date '+%a %b %d %H:%M:%S %Y')" "$1"
}

if [ ! -e "$log_path" ]; then
  emit_notice "waiting for mounted log path: $log_path"
  while [ ! -e "$log_path" ]; do
    sleep 1
  done
fi

if [ -f "$log_path" ]; then
  emit_notice "streaming mounted file: $log_path"
  exec tail -n +1 -f "$log_path"
fi

if [ -d "$log_path" ]; then
  emit_notice "streaming mounted directory: $log_path"

  set -- "$log_path"/*
  if [ ! -e "$1" ]; then
    emit_notice "directory is empty, keeping container alive"
    exec sh -c 'while :; do sleep 3600; done'
  fi

  exec tail -n +1 -f "$log_path"/*
fi

emit_notice "mounted path is not a regular file or directory: $log_path"
exit 1
