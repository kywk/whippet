#!/bin/sh
set -eu
umask 077
exec python3 -B "$(dirname "$0")/lab.py" start-runner "$@"
