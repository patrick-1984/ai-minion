#!/usr/bin/env bash
# Validate package identity, launchers, architecture coverage and signed bytes.
# Usage: verify-apk.sh [--unsigned] [--controller] <apk> <version>
#   --controller  the APK is the Minion controller (android/controller): package cc.nasz.minion.controller, no
#                 launcher, a device admin receiver protected by BIND_DEVICE_ADMIN with its metadata, the
#                 provisioning-mode and policy-compliance activities, and the optional paired adb path (device
#                 control, D18): exactly libminion_spake2.so for arm64-v8a and armeabi-v7a, the BoringSSL notice, the
#                 provenance provider, the pairing screen and SYSTEM_ALERT_WINDOW; signed like the Worker.
# The Worker (without --controller) has none of the device control parts: they are the controller's.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
unsigned=0
controller=0
while [ "$#" -gt 2 ]; do
  case "$1" in
    --unsigned) unsigned=1; shift ;;
    --controller) controller=1; shift ;;
    *) break ;;
  esac
done
[ "$#" = 2 ] || { echo "usage: $0 [--unsigned] [--controller] <apk> <version>" >&2; exit 2; }
apk="$1"
version="${2#v}"
tools="${ANDROID_HOME:-${ANDROID_SDK_ROOT:?set ANDROID_HOME or ANDROID_SDK_ROOT}}/build-tools/35.0.0"
die() { echo "verify-apk: $*" >&2; exit 1; }

badging="$("$tools/aapt" dump badging "$apk")"
package="$(sed -n "s/^package: name='\([^']*\)' versionCode='\([0-9]*\)' versionName='\([^']*\)'.*/\1 \2 \3/p" <<<"$badging")"
read -r package_id version_code actual_version <<<"$package"

verify_signer() {
  "$tools/zipalign" -c -P 16 4 "$apk"
  signer="$("$tools/apksigner" verify --verbose --print-certs "$apk")"
  expected_cert="$(cat "$root/android/signing-cert.sha256")"
  actual_cert="$(sed -n 's/^Signer #[0-9]* certificate SHA-256 digest: //p' <<<"$signer")"
  [ "$actual_cert" = "$expected_cert" ] || die "APK signer is different from the published certificate"
  grep -Eq '^Verified using v[23] scheme .*: true$' <<<"$signer" ||
    die "APK signature scheme verification failed"
  echo "APK signer SHA-256 $actual_cert"
}

if [ "$controller" = 1 ]; then
  [ "$package_id" = cc.nasz.minion.controller ] && [ "$version" = "$actual_version" ] && [ "$version_code" -gt 0 ] ||
    die "expected cc.nasz.minion.controller version $version"
  grep -Fxq "sdkVersion:'29'" <<<"$badging" || die "the controller minSdk must be 29"
  grep -Fxq "targetSdkVersion:'35'" <<<"$badging" || die "targetSdk must be 35"
  if grep -Eq 'launchable-activity' <<<"$badging"; then die "the controller must have no launcher"; fi
  manifest="$("$tools/aapt" dump xmltree "$apk" AndroidManifest.xml)"
  grep -Eq 'android:allowBackup.*0x0$' <<<"$manifest" || die "controller backup must be disabled"
  for needed in 'android.app.action.DEVICE_ADMIN_ENABLED' 'android.app.device_admin' \
      'android.app.action.GET_PROVISIONING_MODE' 'android.app.action.ADMIN_POLICY_COMPLIANCE' \
      'android.permission.BIND_DEVICE_ADMIN' 'cc.nasz.minion.permission.CONTROLLER' \
      'cc.nasz.minion.adbprobe' 'cc.nasz.minion.devicecontrol.DeviceControlActivity'; do
    grep -Fq "$needed" <<<"$manifest" || die "the controller manifest lacks $needed"
  done
  entries="$(unzip -Z1 "$apk")"
  expected_libs="$(printf 'lib/%s/libminion_spake2.so\n' arm64-v8a armeabi-v7a | LC_ALL=C sort)"
  actual_libs="$(grep -E '^lib/' <<<"$entries" | LC_ALL=C sort || true)"
  [ "$actual_libs" = "$expected_libs" ] || die "the controller's native code must be exactly libminion_spake2.so for both ABIs"
  grep -Fxq 'assets/licenses/boringssl-LICENSE.txt' <<<"$entries" || die "missing license notice boringssl-LICENSE.txt"
  grep -Fq "uses-permission: name='android.permission.SYSTEM_ALERT_WINDOW'" <<<"$badging" ||
    die "the controller lacks SYSTEM_ALERT_WINDOW (the TV pairing keypad)"
  [ "$unsigned" = 1 ] || verify_signer
  echo "Verified $package_id $actual_version ($version_code), device control for arm64-v8a and armeabi-v7a"
  exit 0
fi
[ "$package_id" = cc.nasz.minion ] && [ "$version" = "$actual_version" ] && [ "$version_code" -gt 0 ] ||
  die "expected cc.nasz.minion version $version"
grep -Fxq "sdkVersion:'29'" <<<"$badging" || die "minSdk must match the native floor"
grep -Fxq "targetSdkVersion:'35'" <<<"$badging" || die "targetSdk must be 35"
grep -Fq "launchable-activity: name='cc.nasz.minion.MainActivity'" <<<"$badging" || die "missing phone launcher"
grep -Fq "leanback-launchable-activity: name='cc.nasz.minion.MainActivity'" <<<"$badging" || die "missing TV launcher"
manifest="$("$tools/aapt" dump xmltree "$apk" AndroidManifest.xml)"
grep -Eq 'android:extractNativeLibs.*0xffffffff' <<<"$manifest" || die "native executables must be extracted"
grep -Eq 'android:allowBackup.*0x0$' <<<"$manifest" || die "app backup must be disabled"
entries="$(unzip -Z1 "$apk")"
expected="$(for abi in arm64-v8a armeabi-v7a; do
  libs="libminion-launch.so libminion.so libtmux.so"
  for lib in $libs; do
    echo "lib/$abi/$lib"
  done
done | LC_ALL=C sort)"
actual="$(grep -E '^lib/[^/]+/[^/]+[.]so$' <<<"$entries" | LC_ALL=C sort)"
[ "$actual" = "$expected" ] || die "native ABI contents differ from the expected package layout"
for notice in minion-LICENSE.txt tmux-COPYING.txt libevent-LICENSE.txt ncurses-COPYING.txt; do
  grep -Fxq "assets/licenses/$notice" <<<"$entries" || die "missing license notice $notice"
done
grep -Fxq 'assets/terminfo/s/screen-256color' <<<"$entries" || die "missing bundled terminfo"
# Device control is the controller's (D18): the Worker has no SPAKE2, no provider, no overlay, no notice of it.
if grep -Fq 'SYSTEM_ALERT_WINDOW' <<<"$badging"; then die "the Worker APK asks for SYSTEM_ALERT_WINDOW"; fi
if grep -Fq 'cc.nasz.minion.adbprobe' <<<"$manifest"; then die "the Worker APK has the provenance provider"; fi
if grep -Fxq 'assets/licenses/boringssl-LICENSE.txt' <<<"$entries"; then die "the Worker APK has the BoringSSL notice"; fi
  if grep -Fq 'cc.nasz.minion.adbprobe' <<<"$manifest"; then die "device control is off, but the APK has the provenance provider"; fi
  if grep -Fxq 'assets/licenses/boringssl-LICENSE.txt' <<<"$entries"; then die "device control is off, but the APK has its notice"; fi
fi

# The Worker never holds device owner: the device admin receiver is the controller's alone.
if grep -Fq 'android.app.device_admin' <<<"$manifest"; then die "the Worker APK must have no device admin receiver"; fi
grep -Fq 'cc.nasz.minion.ControllerLinkService' <<<"$manifest" || die "the Worker APK lacks the controller link"

if [ "$unsigned" = 0 ]; then
  verify_signer
fi
echo "Verified $package_id $actual_version ($version_code), arm64-v8a and armeabi-v7a"
