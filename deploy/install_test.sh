#!/bin/sh
# install_test.sh: tests of deploy/install.sh, a POSIX harness like
# bootstrap_test.sh. A fake release tree is served as file:// URLs (curl reads
# them), and a fake uname picks the platform. No network is involved.
#
# Usage: sh deploy/install_test.sh
# Needs: sh, curl, tar, awk, sed, sha256sum or shasum. shellcheck is run when it
# is installed.

set -u

HERE=$(cd "$(dirname "$0")" && pwd)
SCRIPT="$HERE/install.sh"
PASS=0
FAIL=0
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
# Keep all tests independent of the host's tmux and package managers.
mkdir "$WORK/installed"
printf '#!/bin/sh\nexit 0\n' >"$WORK/installed/tmux"
chmod +x "$WORK/installed/tmux"
printf '#!/bin/sh\necho 1000\n' >"$WORK/installed/id"
chmod +x "$WORK/installed/id"
for tool in sudo apt-get dnf yum apk pacman zypper brew; do
	printf '#!/bin/sh\nexit 99\n' >"$WORK/installed/$tool"
	chmod +x "$WORK/installed/$tool"
done

ok() {
	PASS=$((PASS + 1))
	printf 'ok   %s\n' "$1"
}
bad() {
	FAIL=$((FAIL + 1))
	printf 'FAIL %s\n' "$1"
	if [ -n "${2:-}" ]; then printf '%s\n' "$2" | sed 's/^/     | /'; fi
}
assert_contains() { # NAME HAYSTACK NEEDLE
	case "$2" in
	*"$3"*) ok "$1" ;;
	*) bad "$1" "missing: $3
in:
$2" ;;
	esac
}
assert_no_file() { # NAME PATH
	if [ ! -e "$2" ]; then ok "$1"; else bad "$1" "exists: $2"; fi
}

sha() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}

# --------------------------------------------------------------- fake release
REL="$WORK/download"
API="$WORK/api"
mkdir -p "$REL" "$API"

# make_release VERSION: archives for every platform of a release; the "binary"
# prints its version and platform.
make_release() {
	v=$1
	kind=${2:-plain}
	d="$REL/$v"
	mkdir -p "$d"
	: >"$d/checksums.txt"
	for p in linux_amd64 linux_arm64 linux_armv7 darwin_amd64 darwin_arm64; do
		b="$WORK/build/$v-$p"
		mkdir -p "$b"
		if [ "$kind" = join ]; then
			# "worker up" records its arguments and its standard input.
			# shellcheck disable=SC2016 # the fake binary expands its own variables
			printf '#!/bin/sh\nif [ "$1 $2" = "worker up" ]; then\n  printf "%%s\\n" "$@" >"$JOINLOG.argv"\n  env | grep "^MINION_JOIN" >"$JOINLOG.env"\n  cat >"$JOINLOG.stdin"\n  [ -z "${FAKE_OUT:-}" ] || echo "$FAKE_OUT"\n  exit "${FAKE_RC:-0}"\nfi\necho "fake-minion %s %s $*"\n' "$v" "$p" >"$b/minion"
		else
			printf '#!/bin/sh\necho "fake-minion %s %s $*"\n' "$v" "$p" >"$b/minion"
		fi
		chmod 755 "$b/minion"
		echo licence >"$b/LICENSE"
		name="minion_${v#v}_$p.tar.gz"
		tar -czf "$d/$name" -C "$b" minion LICENSE
		printf '%s  %s\n' "$(sha "$d/$name")" "$name" >>"$d/checksums.txt"
	done
}
make_release v1.2.0
make_release v1.3.0
make_release v1.6.0 join
printf '{\n  "id": 1,\n  "tag_name": "v1.3.0",\n  "draft": false\n}\n' >"$API/latest"

# fake_uname S M: a directory with a uname that prints S for -s and M for -m.
fake_uname() {
	fu="$WORK/uname-$1-$2"
	mkdir -p "$fu"
	# shellcheck disable=SC2016 # $1 belongs to the fake uname
	printf '#!/bin/sh\ncase "$1" in -s) echo %s ;; -m) echo %s ;; *) echo %s ;; esac\n' "$1" "$2" "$1" >"$fu/uname"
	chmod 755 "$fu/uname"
	printf '%s\n' "$fu"
}

# run_install DIR UNAME_S UNAME_M [VAR=VALUE...]: runs install.sh into DIR and
# sets OUT (stdout and stderr) and RC.
run_install() {
	rd=$1 us=$2 um=$3
	shift 3
	# shellcheck disable=SC2086 # SCRIPT_ARGS is split into words on purpose
	OUT=$(env PATH="$(fake_uname "$us" "$um"):$WORK/installed:$PATH" HOME="$WORK/home" \
		MINION_RELEASE_BASE="file://$REL" MINION_RELEASE_API="file://$API" \
		MINION_INSTALL_DIR="$rd" MINION_VERSION= "$@" sh "$SCRIPT" $SCRIPT_ARGS 2>&1)
	RC=$?
}

# ---------------------------------------------------------------- the cases
SCRIPT_ARGS=

run_install "$WORK/i1" Linux x86_64
assert_contains "latest release, linux amd64: exit 0" "rc=$RC" "rc=0"
assert_contains "latest release is resolved" "$OUT" "minion_1.3.0_linux_amd64.tar.gz (v1.3.0)"
assert_contains "minion version is printed" "$OUT" "fake-minion v1.3.0 linux_amd64 version"

# An isolated PATH contains exactly one package manager and no real sudo.
depbin="$WORK/depbin"
mkdir "$depbin"
for tool in sh env tar gzip curl awk sed head grep mktemp cp chmod mv mkdir rm cat; do
	ln -s "$(command -v "$tool")" "$depbin/$tool"
done
if command -v sha256sum >/dev/null 2>&1; then ln -s "$(command -v sha256sum)" "$depbin/sha256sum"
else ln -s "$(command -v shasum)" "$depbin/shasum"; fi
cp "$(fake_uname Linux x86_64)/uname" "$depbin/uname"
cat >"$depbin/id" <<'EOF'
#!/bin/sh
echo 1000
EOF
cat >"$depbin/sudo" <<'EOF'
#!/bin/sh
echo "sudo $*" >>"$DEP_LOG"
[ "$1" = "-n" ] || exit 1
shift
exec "$@"
EOF
chmod +x "$depbin/id" "$depbin/sudo"
for spec in "apt-get install -y" "dnf install -y" "yum install -y" "apk add --no-cache" \
	"pacman -S --noconfirm --needed" "zypper --non-interactive install" "brew install"; do
	# shellcheck disable=SC2086 # split the command for this case
	set -- $spec
	manager=$1
	cat >"$depbin/$manager" <<'EOF'
#!/bin/sh
echo "${0##*/} $*" >>"$DEP_LOG"
[ "$1" = update ] && exit 0
cp "$DEP_TMUX" "$DEP_BIN/tmux"
EOF
	chmod +x "$depbin/$manager"
	: >"$WORK/deps.log"
	run_install "$WORK/deps" Linux x86_64 PATH="$depbin" DEP_LOG="$WORK/deps.log" DEP_BIN="$depbin" DEP_TMUX="$WORK/installed/tmux"
	assert_contains "$manager installs missing tmux" "rc=$RC" "rc=0"
	assert_contains "$manager arguments" "$(cat "$WORK/deps.log")" "$spec tmux"
	if [ "$manager" != brew ]; then assert_contains "$manager uses noninteractive sudo" "$(cat "$WORK/deps.log")" "sudo -n"; fi
	rm -f "$depbin/$manager" "$depbin/tmux"
done
run_install "$WORK/deps" Linux x86_64 PATH="$depbin"
assert_contains "missing package manager explains how to get tmux" "$OUT" "github.com/tmux/tmux/wiki/Installing"
assert_contains "missing tmux does not block the install" "rc=$RC" "rc=0"

for case in "Linux aarch64 linux_arm64" "Linux arm64 linux_arm64" "Linux armv7l linux_armv7" "Linux armv8l linux_armv7" \
	"Darwin arm64 darwin_arm64" "Darwin x86_64 darwin_amd64"; do
	# shellcheck disable=SC2086 # split the case on purpose
	set -- $case
	run_install "$WORK/arch-$1-$2" "$1" "$2"
	assert_contains "arch mapping $1 $2 -> $3" "$OUT" "fake-minion v1.3.0 $3 version"
done

run_install "$WORK/bad-arch" Linux mips
assert_contains "unknown architecture refused" "$OUT" "unsupported architecture 'mips'"
run_install "$WORK/bad-os" FreeBSD amd64
assert_contains "unknown system refused" "$OUT" "unsupported system 'FreeBSD'"
run_install "$WORK/bad-mac" Darwin armv7l
assert_contains "armv7 on macOS refused" "$OUT" "armv7 on macOS"

run_install "$WORK/pinned" Linux x86_64 MINION_VERSION=1.2.0
assert_contains "MINION_VERSION without v" "$OUT" "fake-minion v1.2.0 linux_amd64 version"
run_install "$WORK/badver" Linux x86_64 MINION_VERSION=latest-ish
assert_contains "invalid MINION_VERSION refused" "$OUT" "invalid MINION_VERSION"

# A tampered archive: the checksum does not match, nothing is installed.
cp -R "$REL/v1.3.0" "$REL/v1.4.0"
for f in "$REL"/v1.4.0/*.tar.gz; do mv "$f" "$(printf '%s' "$f" | sed 's/1\.3\.0/1.4.0/')"; done
sed 's/1\.3\.0/1.4.0/' "$REL/v1.3.0/checksums.txt" >"$REL/v1.4.0/checksums.txt"
printf 'evil' >>"$REL/v1.4.0/minion_1.4.0_linux_amd64.tar.gz"
run_install "$WORK/tampered" Linux x86_64 MINION_VERSION=v1.4.0
assert_contains "checksum mismatch refused" "$OUT" "checksum mismatch"
assert_contains "checksum mismatch exits non-zero" "rc=$RC" "rc=1"
assert_no_file "nothing installed after a mismatch" "$WORK/tampered/minion"

# An archive that checksums.txt does not list.
mkdir -p "$REL/v1.5.0"
cp "$REL/v1.3.0/minion_1.3.0_linux_amd64.tar.gz" "$REL/v1.5.0/minion_1.5.0_linux_amd64.tar.gz"
: >"$REL/v1.5.0/checksums.txt"
run_install "$WORK/unlisted" Linux x86_64 MINION_VERSION=v1.5.0
assert_contains "unlisted archive refused" "$OUT" "not listed in checksums.txt"
assert_no_file "nothing installed for an unlisted archive" "$WORK/unlisted/minion"

# A missing release.
run_install "$WORK/missing" Linux x86_64 MINION_VERSION=v9.9.9
assert_contains "missing release refused" "$OUT" "could not download"

# Default directory: ~/.local/bin when /usr/local/bin is not writable, with a
# PATH hint. (Skipped as root, where /usr/local/bin is writable.)
if [ ! -w /usr/local/bin ]; then
	OUT=$(env PATH="$(fake_uname Linux x86_64):$WORK/installed:/usr/bin:/bin" HOME="$WORK/home" \
		MINION_RELEASE_BASE="file://$REL" MINION_RELEASE_API="file://$API" MINION_VERSION= MINION_INSTALL_DIR= \
		sh "$SCRIPT" 2>&1)
	assert_contains "default dir is ~/.local/bin" "$OUT" "Installed $WORK/home/.local/bin/minion"
	assert_contains "PATH hint" "$OUT" "is not on your PATH"
else
	printf 'skip default directory case (/usr/local/bin is writable)\n'
fi

# An update replaces the binary in place.
run_install "$WORK/i1" Linux x86_64 MINION_VERSION=v1.2.0
assert_contains "reinstall replaces the binary" "$OUT" "fake-minion v1.2.0 linux_amd64 version"
left=$(find "$WORK/i1" -name '.minion.*')
if [ -z "$left" ]; then ok "no staging file is left behind"; else bad "no staging file is left behind" "$left"; fi

# ------------------------------------------------------- --server and --code
# An invitation code: the Worker runs with --server and the code passed on, or,
# without --code, asks for the code on the terminal itself. The join token was
# retired in v0.30.0: --join is refused before anything is downloaded.
CODE=MN-ABCD-EFGH
JL="$WORK/joinlog"
rm -f "$JL".*
SCRIPT_ARGS="--server https://hub.example --code $CODE --name build-1"
run_install "$WORK/c1" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" </dev/null
assert_contains "--server installs and sets up: exit 0" "rc=$RC" "rc=0"
assert_contains "--server announces the share default" "$OUT" "initial sharing: all"
want_argv='worker
up
--server
https://hub.example
--share-existing
all
--code
-
--interactive-replace
--name
build-1'
if [ "$(cat "$JL.argv" 2>/dev/null)" = "$want_argv" ]; then ok "--server runs: worker up --server URL --share-existing all --code - --interactive-replace"; else bad "--server arguments" "$(cat "$JL.argv" 2>/dev/null)"; fi
if [ "$(cat "$JL.stdin" 2>/dev/null)" = "$CODE" ]; then ok "--server hands the code over on stdin only"; else bad "--server code on stdin" "$(cat "$JL.stdin" 2>/dev/null)"; fi
case "$(cat "$JL.argv")$OUT" in
*"$CODE"*) bad "the code is in no argument list and no output" ;;
*) ok "the code is in no argument list and no output" ;;
esac
assert_contains "--server ran the installed binary by absolute path" "$OUT" "Installed $WORK/c1/minion"
# --code - leaves the Worker the caller's standard input.
rm -f "$JL".*
SCRIPT_ARGS="--server https://hub.example --code -"
printf '%s\n' "$CODE" | run_install "$WORK/c1b" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL"
if [ "$(tr '\n' ' ' <"$JL.argv" 2>/dev/null)" = "worker up --server https://hub.example --share-existing all --code - --interactive-replace " ]; then
	ok "--server --code - runs: worker up --server URL --share-existing all --code -"
else
	bad "--server --code - arguments" "$(cat "$JL.argv" 2>/dev/null)"
fi
if [ "$(cat "$JL.stdin" 2>/dev/null)" = "$CODE" ]; then ok "--code - passes the caller's stdin through"; else bad "--code - stdin" "$(cat "$JL.stdin" 2>/dev/null)"; fi
rm -f "$JL".*
SCRIPT_ARGS="--server https://hub.example"
run_install "$WORK/c2" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" </dev/null
if [ "$(tr '\n' ' ' <"$JL.argv" 2>/dev/null)" = "worker up --server https://hub.example --share-existing all --interactive-replace " ]; then
	ok "--server without --code leaves the code to the Worker's prompt"
else
	bad "--server without --code" "$(cat "$JL.argv" 2>/dev/null)"
fi
# An existing Worker that is kept is not reported as set up.
rm -f "$JL".*
SCRIPT_ARGS="--server https://hub.example --code $CODE --keep"
run_install "$WORK/c-keep" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" FAKE_OUT="minion: join skipped: existing Worker kept" </dev/null
assert_contains "--keep is passed on instead of the question" "$(tr '\n' ' ' <"$JL.argv" 2>/dev/null)" "--code - --keep "
case "$(cat "$JL.argv" 2>/dev/null)" in
*--interactive-replace*) bad "--keep does not also ask" ;;
*) ok "--keep does not also ask" ;;
esac
case "$OUT" in
*"Worker is set up"*) bad "a kept Worker is not reported as set up" "$OUT" ;;
*) ok "a kept Worker is not reported as set up" ;;
esac
assert_contains "a kept Worker ends with the neutral summary" "$OUT" "install.sh: finished (see the summary above)."
SCRIPT_ARGS="--code $CODE"
run_install "$WORK/c3" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL"
assert_contains "--code without --server is refused" "$OUT" "--code needs --server"
assert_no_file "--code without --server installs nothing" "$WORK/c3/minion"

# The retired join token: --join is refused, and MINION_JOIN is not read.
for args in "--join" "--join --server https://hub.example"; do
	SCRIPT_ARGS=$args
	run_install "$WORK/c4" Linux x86_64 MINION_VERSION=v1.6.0 MINION_JOIN="mnj1-AAAAAAAA.BBBBBBBB-secret-token-text" JOINLOG="$JL"
	assert_contains "$args is refused as retired" "$OUT" "were retired in v0.30.0"
	assert_no_file "$args installs nothing" "$WORK/c4/minion"
done
for mode in --service --root --compose; do
	SCRIPT_ARGS=$mode
	run_install "$WORK/c5" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" MINION_SYSTEMD_DIR="$WORK"
	assert_contains "$mode without --server is refused" "$OUT" "needs --server and the Hub address"
	assert_no_file "$mode without --server installs nothing" "$WORK/c5/minion"
done

SA="--server https://hub.example --code $CODE"

# Acceptance is explicit, disclosed, and carried to the Worker once.
SCRIPT_ARGS="$SA --accept-usage"
rm -f "$JL".*
run_install "$WORK/j-usage" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL"
assert_contains "usage acceptance still sets up" "rc=$RC" "rc=0"
assert_contains "usage disclosure covers unshared sessions" "$OUT" "including unshared sessions"
assert_contains "usage disclosure covers folder, model and token metadata" "$OUT" "session names, folders, models, account identifiers, timing, token counts"
assert_contains "usage disclosure grants no terminal access" "$OUT" "grants no terminal content or control access"
assert_contains "usage disclosure names the exporter opt-out" "$OUT" "Control the integration with usage_claude_exporter=off."
if [ "$(grep -xc -- '--accept-usage' "$JL.argv")" = 1 ]; then
	ok "the Worker receives one acceptance flag"
else
	bad "the Worker receives one acceptance flag"
fi
SCRIPT_ARGS="--accept-usage"
run_install "$WORK/usage-no-join" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL"
assert_contains "usage acceptance alone is refused" "$OUT" "--accept-usage needs an enrollment mode"
assert_no_file "usage acceptance alone installs nothing" "$WORK/usage-no-join/minion"

rm -f "$JL".*
SCRIPT_ARGS="$SA --share later"
run_install "$WORK/j2" Linux x86_64 MINION_VERSION=v1.6.0 MINION_SHARE_EXISTING=all JOINLOG="$JL"
assert_contains "--share later is passed on" "$(cat "$JL.argv" 2>/dev/null | tr '\n' ' ')" "--share-existing later"
SCRIPT_ARGS="$SA --share everything"
run_install "$WORK/j2b" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL"
assert_contains "a bad --share is refused" "$OUT" "--share must be all, none or later"
assert_no_file "a bad --share installs nothing" "$WORK/j2b/minion"

# A join token left in the environment is not passed on to the Worker.
SCRIPT_ARGS=$SA
rm -f "$JL".*
run_install "$WORK/j-env" Linux x86_64 MINION_VERSION=v1.6.0 MINION_JOIN="mnj1-AAAAAAAA.BBBBBBBB-secret-token-text" MINION_JOIN_FILE=/run/secrets/minion_join JOINLOG="$JL"
assert_contains "an invitation code sets up with a join token in the environment" "rc=$RC" "rc=0"
if [ -f "$JL.env" ] && [ ! -s "$JL.env" ]; then ok "the Worker gets no join token from the environment"; else bad "the Worker gets no join token from the environment" "$(cat "$JL.env" 2>/dev/null)"; fi

SCRIPT_ARGS=$SA
rm -f "$JL".*
run_install "$WORK/j3" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" FAKE_RC=3
assert_contains "a failing set-up keeps its exit status" "rc=$RC" "rc=3"

# A system service needs systemd: without it the refusal says why and names
# "Run as me", before anything is downloaded or installed.
SCRIPT_ARGS="$SA --service"
run_install "$WORK/nosd-service" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" MINION_SYSTEMD_DIR="$WORK/no-such-systemd"
assert_contains "--service without systemd says so" "$OUT" "does not run systemd (for example a container such as a Coder workspace)"
assert_contains "--service without systemd names the working command" "$OUT" "run the same command without --service; it starts the Worker now and again at login"
assert_no_file "--service without systemd installs nothing" "$WORK/nosd-service/minion"

# --root keeps working without systemd: the Worker's own root login fallback
# serves root's sessions, so the installer must hand over instead of refusing.
mkdir -p "$WORK/rootid-nosd"
printf '#!/bin/sh\necho 0\n' >"$WORK/rootid-nosd/id"
chmod +x "$WORK/rootid-nosd/id"
# mktemp stages under the test directory instead of /var/tmp and stops at
# /usr/local/bin, so nothing of the host is touched.
mkdir -p "$WORK/vartmp"
real_mktemp=$(command -v mktemp)
cat >"$WORK/rootid-nosd/mktemp" <<FAKE
#!/bin/sh
case "\$*" in
*/usr/local/bin/*) echo "fake mktemp: \$*" >&2; exit 1 ;;
"-d /var/tmp/"*) exec "$real_mktemp" -d "$WORK/vartmp/\${2#/var/tmp/}" ;;
esac
exec "$real_mktemp" "\$@"
FAKE
chmod +x "$WORK/rootid-nosd/mktemp"
SCRIPT_ARGS="$SA --root"
rm -f "$JL".*
run_install "$WORK/nosd-root" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" MINION_SYSTEMD_DIR="$WORK/no-such-systemd" PATH="$WORK/rootid-nosd:$(fake_uname Linux x86_64):$WORK/installed:$PATH"
case $OUT in
*"does not run systemd"*) bad "--root without systemd is not refused by the installer" "$OUT" ;;
*) ok "--root without systemd is not refused by the installer" ;;
esac
assert_contains "--root without systemd goes on to install into /usr/local/bin" "$OUT" "fake mktemp: /usr/local/bin/.minion."
# The hand-off after the install: join_worker runs the binary it is given by
# path (the test's copy instead of /usr/local/bin/minion) as
# "worker up --as-user root", with the code on standard input only. The
# installer's functions are loaded without its last line, which runs main.
rm -f "$JL".*
mkdir -p "$WORK/root-handoff"
tar -xzf "$REL/v1.6.0/minion_1.6.0_linux_amd64.tar.gz" -C "$WORK/root-handoff" minion
sed '$d' "$SCRIPT" >"$WORK/root-handoff/functions.sh"
# shellcheck disable=SC2016 # the inner shell expands these
OUT=$(env PATH="$WORK/rootid-nosd:$WORK/installed:$PATH" JOINLOG="$JL" CODE="$CODE" HANDOFF="$WORK/root-handoff" sh -c '
	. "$HANDOFF/functions.sh"
	mode=root dir=$HANDOFF server=https://hub.example code=$CODE share=all decision= accept_usage=0
	join_worker --name build-1' 2>&1)
RC=$?
assert_contains "--root hand-off: exit 0" "rc=$RC" "rc=0"
if [ "$(tr '\n' ' ' <"$JL.argv" 2>/dev/null)" = "worker up --as-user root --server https://hub.example --share-existing all --code - --interactive-replace --name build-1 " ]; then
	ok "--root hands over to: worker up --as-user root --server URL --share-existing all --code - --interactive-replace"
else
	bad "--root hand-off arguments" "$(cat "$JL.argv" 2>/dev/null)"
fi
if [ "$(cat "$JL.stdin" 2>/dev/null)" = "$CODE" ]; then ok "--root hand-off passes the code on stdin only"; else bad "--root hand-off code on stdin" "$(cat "$JL.stdin" 2>/dev/null)"; fi
SCRIPT_ARGS=$SA

# root is refused: the Worker is the user's.
mkdir "$WORK/rootid"
printf '#!/bin/sh\necho 0\n' >"$WORK/rootid/id"
chmod +x "$WORK/rootid/id"
run_install "$WORK/j6" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" PATH="$WORK/rootid:$(fake_uname Linux x86_64):$WORK/installed:$PATH"
assert_contains "set-up as root is refused" "$OUT" "without sudo"
assert_no_file "nothing is installed as root" "$WORK/j6/minion"

# A tampered or truncated archive is rejected before the binary exists, so the
# code is never handed over.
for bad in tampered truncated; do
	nv=v1.7.$([ "$bad" = tampered ] && echo 0 || echo 1)
	mkdir -p "$REL/$nv"
	for f in "$REL"/v1.6.0/*.tar.gz; do cp "$f" "$REL/$nv/$(basename "$f" | sed "s/1\.6\.0/${nv#v}/")"; done
	sed "s/1\.6\.0/${nv#v}/" "$REL/v1.6.0/checksums.txt" >"$REL/$nv/checksums.txt"
	a="$REL/$nv/minion_${nv#v}_linux_amd64.tar.gz"
	if [ "$bad" = tampered ]; then printf 'evil' >>"$a"; else head -c 100 "$a" >"$a.cut" && mv "$a.cut" "$a"; fi
	rm -f "$JL".*
	run_install "$WORK/j-$bad" Linux x86_64 MINION_VERSION="$nv" JOINLOG="$JL"
	assert_contains "$bad archive refused with --server" "$OUT" "checksum mismatch"
	assert_no_file "$bad archive: nothing installed" "$WORK/j-$bad/minion"
	assert_no_file "$bad archive: the set-up never ran" "$JL.argv"
done

# The signed checksums digest is enforced.
rm -f "$JL".*
run_install "$WORK/n2" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" MINION_CHECKSUMS_SHA256="$(sha "$REL/v1.6.0/checksums.txt")"
assert_contains "the signed checksums digest is accepted" "rc=$RC" "rc=0"
assert_contains "a finished set-up says so" "$OUT" "install.sh: finished"
rm -f "$JL".*
run_install "$WORK/n3" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" MINION_CHECKSUMS_SHA256="$(printf 'x' | { sha256sum 2>/dev/null || shasum -a 256; } | cut -d' ' -f1)"
assert_contains "a checksums.txt that is not the signed one is refused" "$OUT" "does not match the signed release"
assert_no_file "…nothing installed" "$WORK/n3/minion"
assert_no_file "…and the set-up never ran" "$JL.argv"
# A stream cut right after "main" runs nothing.
rm -f "$JL".*
# shellcheck disable=SC2086 # SA is split into words on purpose
sed '$s/.*/main/' "$SCRIPT" | env PATH="$(fake_uname Linux x86_64):$WORK/installed:$PATH" HOME="$WORK/home" MINION_RELEASE_BASE="file://$REL" \
	MINION_INSTALL_DIR="$WORK/n4" MINION_VERSION=v1.6.0 JOINLOG="$JL" sh -s -- $SA >/dev/null 2>&1
assert_no_file "a stream cut right after main installs nothing" "$WORK/n4/minion"

# The simple one-liner pipes the script into sh: "sh -s -- --server URL --code
# CODE" passes the flags, the code still arrives on stdin of the binary only
# (stdin of sh is the script), and a pipe cut before the last line runs nothing.
SCRIPT_ARGS=
rm -f "$JL".*
# shellcheck disable=SC2086 # SA is split into words on purpose
OUT=$(cat "$SCRIPT" | env PATH="$(fake_uname Linux x86_64):$WORK/installed:$PATH" HOME="$WORK/home" MINION_RELEASE_BASE="file://$REL" \
	MINION_INSTALL_DIR="$WORK/p1" MINION_VERSION=v1.6.0 JOINLOG="$JL" sh -s -- $SA 2>&1)
if [ "$(cat "$JL.stdin" 2>/dev/null)" = "$CODE" ] && [ "$(sed -n 3p "$JL.argv")" = "--server" ]; then ok "piped: sh -s -- --server sets up, code on stdin of the binary"; else bad "piped set-up" "$OUT"; fi
case "$(cat "$JL.argv")$OUT" in *"$CODE"*) bad "piped: the code is in argv or output" ;; *) ok "piped: the code is in no argument list and no output" ;; esac
rm -f "$JL".*
# shellcheck disable=SC2086 # SA is split into words on purpose
OUT=$(sed '$d' "$SCRIPT" | env PATH="$(fake_uname Linux x86_64):$WORK/installed:$PATH" HOME="$WORK/home" MINION_RELEASE_BASE="file://$REL" \
	MINION_INSTALL_DIR="$WORK/p2" MINION_VERSION=v1.6.0 JOINLOG="$JL" sh -s -- $SA 2>&1)
assert_no_file "piped, truncated before the last line: nothing installed" "$WORK/p2/minion"
assert_no_file "piped, truncated: the set-up never ran" "$JL.argv"
# shellcheck disable=SC2086 # SA is split into words on purpose
head -c 3000 "$SCRIPT" | env PATH="$(fake_uname Linux x86_64):$WORK/installed:$PATH" HOME="$WORK/home" MINION_RELEASE_BASE="file://$REL" \
	MINION_INSTALL_DIR="$WORK/p3" MINION_VERSION=v1.6.0 JOINLOG="$JL" sh -s -- $SA >/dev/null 2>&1
assert_no_file "piped, cut mid-script: nothing installed" "$WORK/p3/minion"
SCRIPT_ARGS=$SA

# Missing tmux stops a set-up before anything is installed or used.
run_install "$WORK/j7" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL" PATH="$depbin"
assert_contains "--server without tmux stops" "$OUT" "tmux is needed for a Worker"
assert_no_file "--server without tmux installs nothing" "$WORK/j7/minion"

# An unknown option is refused; without --server nothing is set up.
SCRIPT_ARGS=--bogus
run_install "$WORK/j8" Linux x86_64 MINION_VERSION=v1.6.0
assert_contains "unknown option refused" "$OUT" "unknown option '--bogus'"
SCRIPT_ARGS=
rm -f "$JL".*
run_install "$WORK/j9" Linux x86_64 MINION_VERSION=v1.6.0 JOINLOG="$JL"
assert_no_file "without --server nothing is set up" "$JL.argv"

# The whole script runs from its last line: a copy cut short runs nothing.
sed '$d' "$SCRIPT" >"$WORK/cut.sh"
OUT=$(env HOME="$WORK/home" MINION_RELEASE_BASE="file://$REL" MINION_INSTALL_DIR="$WORK/cut" MINION_VERSION=v1.6.0 sh "$WORK/cut.sh" 2>&1)
assert_no_file "a script without its last line installs nothing" "$WORK/cut/minion"

# Compose enrolls through a disposable container, then runs only credential-free services.
mkdir "$WORK/compose" "$WORK/dockerbin"
printf '#!/bin/sh\nexit 0\n' >"$REL/v1.6.0/bootstrap.sh"
cat >"$WORK/dockerbin/docker" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"$DOCKER_LOG"
if [ -n "${COMPOSE_PROJECT_NAME:-}" ]; then printf 'inherited COMPOSE_PROJECT_NAME=%s\n' "$COMPOSE_PROJECT_NAME" >>"$DOCKER_LOG"; fi
if [ "$1 $2" = "volume inspect" ]; then
	case " ${DOCKER_VOLUMES:-} " in *" $3 "*) exit 0 ;; *) exit 1 ;; esac
fi
if [ "$2" = run ]; then cat >"$DOCKER_LOG.stdin"; fi
EOF
chmod +x "$WORK/dockerbin/docker"
real_docker=$(command -v docker || true)

# Compose with --server and an invitation code: the code goes to the
# disposable container on stdin, never into files, arguments or output.
: >"$WORK/docker.log"
compose_out=$(cd "$WORK/compose" && env PATH="$WORK/dockerbin:$(fake_uname Linux x86_64):$WORK/installed:$PATH" \
	MINION_RELEASE_BASE="file://$REL" MINION_VERSION=v1.6.0 DOCKER_LOG="$WORK/docker.log" \
	sh "$SCRIPT" --compose --server https://hub.example --code "$CODE" --name 'CodeBox' --share none --accept-usage 2>&1)
assert_contains "Compose with a code runs configure-only via stdin" "$(cat "$WORK/docker.log")" "worker up --configure-only --server https://hub.example --code - --share-existing none --name CodeBox --accept-usage"
assert_contains "Compose prints the project directory" "$compose_out" "minion-worker-codebox"
if grep -Fq -- '--accept-usage' "$WORK/compose/minion-worker-codebox/compose.yaml"; then
	bad "Compose keeps acceptance out of the persistent startup"
else
	ok "Compose keeps acceptance out of the persistent startup"
fi
if [ -n "$real_docker" ] && "$real_docker" compose version >/dev/null 2>&1; then
	if "$real_docker" compose -f "$WORK/compose/minion-worker-codebox/compose.yaml" config -q; then ok "generated Compose file validates"; else bad "generated Compose file validates"; fi
fi
assert_contains "Compose with a code starts in the background" "$(cat "$WORK/docker.log")" "compose up -d"
assert_contains "Compose receives the code on stdin" "$(cat "$WORK/docker.log.stdin")" "$CODE"
case "$(cat "$WORK/compose/minion-worker-codebox/compose.yaml" "$WORK/docker.log")$compose_out" in
*"$CODE"*) bad "Compose keeps the code out of files, arguments and output" ;;
*) ok "Compose keeps the code out of files, arguments and output" ;;
esac
compose_out=$(cd "$WORK/compose" && env PATH="$WORK/dockerbin:$(fake_uname Linux x86_64):$WORK/installed:$PATH" \
	MINION_RELEASE_BASE="file://$REL" MINION_VERSION=v1.6.0 DOCKER_LOG="$WORK/docker.log" \
	sh "$SCRIPT" --compose --server https://hub.example --name 'NoCode' 2>&1)
assert_contains "Compose with --server and no code is refused" "$compose_out" "--compose with --server needs the invitation code"
assert_no_file "Compose without a code creates no project" "$WORK/compose/minion-worker-nocode"
compose_out=$(cd "$WORK/compose" && env PATH="$WORK/dockerbin:$(fake_uname Linux x86_64):$WORK/installed:$PATH" \
	MINION_RELEASE_BASE="file://$REL" MINION_VERSION=v1.6.0 DOCKER_LOG="$WORK/docker.log" \
	sh "$SCRIPT" --compose --server https://hub.example --code "$CODE" --name 'CodeBox' 2>&1)
assert_contains "an existing Compose project is untouched" "$compose_out" "minion-worker-codebox already exists"
# A valid Worker name with characters a project name refuses: only the
# project name maps them to dashes; the Worker keeps its name.
: >"$WORK/docker.log"
compose_out=$(cd "$WORK/compose" && env PATH="$WORK/dockerbin:$(fake_uname Linux x86_64):$WORK/installed:$PATH" \
	MINION_RELEASE_BASE="file://$REL" MINION_VERSION=v1.6.0 DOCKER_LOG="$WORK/docker.log" \
	sh "$SCRIPT" --compose --server https://hub.example --code "$CODE" --name 'build+arm' 2>&1)
assert_contains "Compose accepts a Worker name with a plus" "$compose_out" "minion-worker-build-arm"
assert_contains "Compose keeps the Worker name as given" "$(cat "$WORK/docker.log")" "--name build+arm"
assert_contains "Compose names the project without the plus" "$(cat "$WORK/compose/minion-worker-build-arm/compose.yaml")" "name: minion-worker-build-arm"
# The same name in another directory: the existing project's volumes (the
# identity of another Worker) are never reused; the next free name is taken.
mkdir "$WORK/compose2"
: >"$WORK/docker.log"
compose_out=$(cd "$WORK/compose2" && env PATH="$WORK/dockerbin:$(fake_uname Linux x86_64):$WORK/installed:$PATH" \
	MINION_RELEASE_BASE="file://$REL" MINION_VERSION=v1.6.0 DOCKER_LOG="$WORK/docker.log" \
	DOCKER_VOLUMES="minion-worker-codebox_worker-data minion-worker-codebox-2_worker-data" \
	sh "$SCRIPT" --compose --server https://hub.example --code "$CODE" --name 'CodeBox' 2>&1)
assert_contains "Compose says it takes another project name" "$compose_out" "this one is the project minion-worker-codebox-3"
assert_contains "Compose with existing volumes uses a new project" "$(cat "$WORK/compose2/minion-worker-codebox-3/compose.yaml")" "name: minion-worker-codebox-3"
assert_no_file "Compose with existing volumes leaves the old project name" "$WORK/compose2/minion-worker-codebox"
assert_contains "Compose with existing volumes keeps the Worker name" "$(cat "$WORK/docker.log")" "--name CodeBox"
# An inherited COMPOSE_PROJECT_NAME would override the name in compose.yaml
# and mount another project's volumes: the installer clears it.
mkdir "$WORK/compose3"
: >"$WORK/docker.log"
compose_out=$(cd "$WORK/compose3" && env PATH="$WORK/dockerbin:$(fake_uname Linux x86_64):$WORK/installed:$PATH" \
	MINION_RELEASE_BASE="file://$REL" MINION_VERSION=v1.6.0 DOCKER_LOG="$WORK/docker.log" \
	COMPOSE_PROJECT_NAME=minion-worker-other \
	sh "$SCRIPT" --compose --server https://hub.example --code "$CODE" --name 'Inherit' 2>&1)
if grep -Fq 'inherited COMPOSE_PROJECT_NAME' "$WORK/docker.log"; then
	bad "Compose ignores an inherited COMPOSE_PROJECT_NAME" "$(cat "$WORK/docker.log")"
else
	ok "Compose ignores an inherited COMPOSE_PROJECT_NAME"
fi
assert_contains "Compose prints commands that name the project" "$compose_out" "docker compose -p minion-worker-inherit logs minion-worker"

if command -v shellcheck >/dev/null 2>&1; then
	if SC=$(shellcheck -s sh "$SCRIPT" "$0" 2>&1); then ok "shellcheck"; else bad "shellcheck" "$SC"; fi
else
	printf 'skip shellcheck (not installed)\n'
fi

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
