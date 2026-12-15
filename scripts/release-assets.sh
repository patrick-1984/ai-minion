#!/usr/bin/env bash
# Stage verified payload copies for GoReleaser and print this release's build
# tags and prior image digest as GitHub step outputs.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=test/smoke/common.sh
. "$here/../test/smoke/common.sh"

[ "$#" -eq 1 ] || smoke_die "usage: release-assets.sh PREVIOUS_DOWNLOAD_DIR"
base=$1
smoke_require_tag "$TAG"
declare -A build=([hub]="$BUILD_HUB" [worker]="$MINION_BUILD_WORKER" [android]="$BUILD_ANDROID" [tray]="$BUILD_TRAY")
declare -A origin=() copied=() seen=()
components=(hub worker android tray)
reuse=false
for component in "${components[@]}"; do
	origin[$component]=$TAG
	copied[$component]=0
	case ${build[$component]} in
	true) ;;
	false) reuse=true ;;
	*) smoke_die "missing build decision for $component" ;;
	esac
done

base_digest=""
if [ "$reuse" = true ]; then
	smoke_require_tag "$PREVIOUS"
	[[ $PREVIOUS != *-rc.* && $TAG != *-rc.* && $PREVIOUS != "$TAG" ]] ||
		smoke_die "component copies require a previous stable release"
	previous_version=${PREVIOUS#v}
	version=${TAG#v}
	state=$(gh release view "$PREVIOUS" --repo "$SMOKE_REPO" --json tagName,isDraft,isPrerelease)
	jq -e --arg tag "$PREVIOUS" '.tagName == $tag and .isDraft == false and .isPrerelease == false' <<<"$state" >/dev/null ||
		smoke_die "previous release $PREVIOUS is not published as stable"
	patterns=(--pattern checksums.txt --pattern checksums.txt.sigstore.json
		--pattern release-manifest.json --pattern release-manifest.json.sigstore.json)
	if [ "$MINION_BUILD_WORKER" = false ]; then
		patterns+=(--pattern "minion_${previous_version}_*" --pattern "minion-${previous_version}-*.rpm")
	fi
	if [ "$BUILD_ANDROID" = false ]; then patterns+=(--pattern "minion-android-${previous_version}.apk"); fi
	if [ "$BUILD_TRAY" = false ]; then patterns+=(--pattern "minion-tray-${previous_version}-*"); fi
	mkdir -p "$base"
	gh release download "$PREVIOUS" --repo "$SMOKE_REPO" --dir "$base" "${patterns[@]}"
	smoke_verify_blob "$base/checksums.txt" "$PREVIOUS"
	smoke_verify_blob "$base/release-manifest.json" "$PREVIOUS"
	manifest=$base/release-manifest.json
	jq -e --arg tag "$PREVIOUS" '.schema == 1 and .version == $tag' "$manifest" >/dev/null ||
		smoke_die "invalid release manifest for $PREVIOUS"
	for component in "${components[@]}"; do
		if [ "${build[$component]}" = true ]; then continue; fi
		origin[$component]=$(jq -er --arg component "$component" --arg tag "$PREVIOUS" '
			if has("components") then .components[$component] | strings else $tag end' "$manifest")
		smoke_require_tag "${origin[$component]}"
		[[ ${origin[$component]} != *-rc.* ]] || smoke_die "invalid stable build tag for $component"
	done
	if [ "$BUILD_HUB" = false ]; then
		base_digest=$(jq -er --arg repo "$SMOKE_IMAGE" '.image | select(.repository == $repo).digest | strings' "$manifest")
		[[ $base_digest =~ ^sha256:[0-9a-f]{64}$ ]] || smoke_die "invalid previous image digest"
	fi

	# Verify by original filename and SHA-256, before staging under the new
	# release names. The source tag and embedded build tag can differ.
	while read -r sum name; do
		name=${name#\*}
		[[ $sum =~ ^[0-9a-f]{64}$ && $name =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] ||
			smoke_die "malformed checksum entry in $PREVIOUS"
		[ -z "${seen[$name]:-}" ] || smoke_die "duplicate checksum for $name in $PREVIOUS"
		seen[$name]=1
		case $name in
		"minion_${previous_version}_"* | "minion-${previous_version}-"*.rpm) component=worker ;;
		"minion-android-${previous_version}.apk") component=android ;;
		"minion-tray-${previous_version}-"*) component=tray ;;
		bootstrap.sh | install.sh | install.ps1 | android.sh | esp32.sh) continue ;;
		*) smoke_die "unclassified release payload $name in $PREVIOUS" ;;
		esac
		if [ "${build[$component]}" = true ]; then continue; fi
		renamed=${name/"$previous_version"/"$version"}
		[ -f "$base/$name" ] || smoke_die "missing previous asset $name"
		[ "$(smoke_sha256 "$base/$name")" = "$sum" ] || smoke_die "$name does not match the signed checksum for $PREVIOUS"
		mkdir -p "$component-dist"
		[ ! -e "$component-dist/$renamed" ] || smoke_die "duplicate staged asset $renamed"
		cp -- "$base/$name" "$component-dist/$renamed"
		copied[$component]=$((copied[$component] + 1))
	done < "$base/checksums.txt"
	for file in "$base"/*; do
		name=${file##*/}
		case $name in
		checksums.txt | checksums.txt.sigstore.json | release-manifest.json | release-manifest.json.sigstore.json) ;;
		*) [ -n "${seen[$name]:-}" ] || smoke_die "$name is absent from the signed checksums for $PREVIOUS" ;;
		esac
	done
	for component in worker android tray; do
		if [ "${build[$component]}" = true ]; then continue; fi
		[ "${copied[$component]}" -gt 0 ] || smoke_die "no signed $component assets found in $PREVIOUS"
	done
fi

origins=$(jq -cn --arg hub "${origin[hub]}" --arg worker "${origin[worker]}" \
	--arg android "${origin[android]}" --arg tray "${origin[tray]}" '{hub:$hub, worker:$worker, android:$android, tray:$tray}')
printf 'components=%s\nworker=%s\nandroid=%s\nbase_digest=%s\n' "$origins" "${origin[worker]}" "${origin[android]}" "$base_digest"
