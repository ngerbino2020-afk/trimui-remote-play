#!/bin/sh
# Only this app directory is needed. Keep credentials and output off disk.
cd "$(dirname "$0")" || exit 1
umask 077
ulimit -c 0 2>/dev/null || :
unset LD_PRELOAD
export GOTRACEBACK=none
export GOMEMLIMIT=192MiB
export GOMAXPROCS=4
[ -x ./bin/remoteplay ] || chmod u+x ./bin/remoteplay || exit 1
exec ./bin/remoteplay </dev/null >/dev/null 2>&1
