#!/bin/sh
# Use only stock system paths. Do not load libraries from inherited SD paths.
unset LD_PRELOAD LD_AUDIT LD_DEBUG LD_DEBUG_OUTPUT LD_PROFILE CDPATH
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
export LD_LIBRARY_PATH=/lib:/usr/lib:/usr/trimui/lib
umask 077
ulimit -c 0 2>/dev/null || :
case "$0" in
  */*) cd "${0%/*}" || exit 1 ;;
esac
export GOTRACEBACK=none GOMEMLIMIT=192MiB GOMAXPROCS=4
# Only fixed labels go to disk. Rename the temporary file without following
# an existing status-file symlink. A read-only card can still run the app.
record_status() {
    f=$(mktemp ./status.XXXXXX) || return
    printf '%s\n' "$1" >"$f" && mv -f "$f" ./startup.txt
}
record_status starting
# Use the digest injected by build.ps1, never a command from the manifest.
actual=$(/usr/bin/sha256sum ./bin/remoteplay 2>/dev/null)
if [ "${actual%% *}" != '@BINARY_SHA256@' ]; then
    record_status integrity
    exit 1
fi
if [ ! -x ./bin/remoteplay ] && ! chmod 755 ./bin/remoteplay ; then
    record_status permissions
    exit 1
fi
./bin/remoteplay </dev/null >/dev/null 2>&1
rc=$?
case "$rc" in
    0) record_status closed ;;
    20) record_status sdl ;;
    21) record_status display ;;
    22) record_status renderer ;;
    126|127) record_status loader ;;
    *) record_status interrupted ;;
esac
exit "$rc"
