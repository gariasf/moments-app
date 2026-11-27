#!/bin/sh
set -eu

scratch=$1
test_set=$2
app_url=http://127.0.0.1:$(cat "$scratch/port")
. "$scratch/data/share.env"
umask 077
work_folder=$(mktemp -d)
printf 'user = "%s:%s"\n' "$SHARE_R2_ACCESS_KEY_ID" "$SHARE_R2_SECRET_ACCESS_KEY" >"$work_folder/credential"
: >"$work_folder/links"

fail() { echo "FAIL: $*" >&2; exit 1; }
to_bucket() { curl -fsS -K "$work_folder/credential" --aws-sigv4 aws:amz:auto:s3 "$@"; }
bucket_keys() { to_bucket -o "$work_folder/listing" "$SHARE_R2_ENDPOINT/$SHARE_BUCKET?list-type=2" && grep -o '<Key>[^<]*</Key>' "$work_folder/listing" | sort; }
status_of() { curl -sS -o /dev/null -w '%{http_code}' "$@"; }
now_ms() { echo $(($(date +%s%N) / 1000000)); }
link_of() {
	wanted_token=$1 listing_url=$2
	curl -fsS "$listing_url" | jq -c --arg token "$wanted_token" '.[] | select(.token == $token)'
}
remove_run_objects() {
	copies=$(jq -r '.[] | .copy, .sending, .removing | strings' "$scratch/Moments/.moments/share-links.json" 2>/dev/null || true)
	keys=$(while read -r token links_url; do echo "links/$token counts/$token"; done <"$work_folder/links")
	for copy in $copies; do keys="$keys copies/$copy.mp4 copies/$copy.jpg"; done
	for key in $keys; do to_bucket -X DELETE -o /dev/null "$SHARE_R2_ENDPOINT/$SHARE_BUCKET/$key" || true; done
	rm -rf "$work_folder"
}
trap remove_run_objects EXIT
trap 'exit 1' HUP INT TERM

bucket_keys >"$work_folder/keys-before"

share() {
	trait=$1 traits_in_test_set=$2 rate_in_132=$3
	title="Share check $trait"
	path=$(grep -v '^#' "$test_set" | grep -F "$traits_in_test_set" | head -n 1 | cut -f1)
	[ -n "$path" ] || fail "no Source in the test set has $traits_in_test_set"
	if ! curl -fsS "$app_url/api/moments" | jq -e --arg title "$title" 'any(.[]; .title == $title)' >/dev/null; then
		jq -n --arg title "$title" --arg path "$path" '{title: $title, path: $path, start: 300, end: 360}' |
			curl -fsS -o /dev/null -d @- "$app_url/api/saves"
		while state=$(curl -fsS "$app_url/api/saves" | jq -r --arg title "$title" 'map(select(.title == $title))[0] | "\(.state // "done") \(.error // "")"'); do
			case $state in done*) break ;; failed*) fail "the $trait Moment's Save $state" ;; '') fail "the app doesn't answer" ;; esac
			sleep 1
		done
	fi
	links_url=$app_url/api/moments/$(jq -rn --arg title "$title" '$title | @uri')/links
	posted_ms=$(now_ms)
	token=$(curl -fsS -d '{"expiry":"7d"}' "$links_url" | jq -r .token)
	echo "$token $links_url" >>"$work_folder/links"
	converted_ms=
	while :; do
		link=$(link_of "$token" "$links_url")
		case $(echo "$link" | jq -r .state) in
		preparing | waiting) ;;
		uploading) [ -n "$converted_ms" ] || converted_ms=$(now_ms) ;;
		live) break ;;
		*) fail "the $trait link is $link" ;;
		esac
		sleep 0.5
	done
	[ -n "$converted_ms" ] || converted_ms=$(now_ms)
	address=$(echo "$link" | jq -r .address)
	[ "$(status_of "$address")" = 200 ] || fail "the $trait link's page doesn't answer 200"
	curl -fsS -o "$work_folder/copy.mp4" "$address/video"
	ffprobe -v error -show_entries stream=codec_type,codec_name,profile,pix_fmt,width,height,color_transfer,channels,sample_rate:stream_tags:format=duration:format_tags \
		-of json "$work_folder/copy.mp4" >"$work_folder/probe.json"
	mismatches=$(jq -r '([.streams[] | select(.codec_type == "video")][0] // {}) as $video | ([.streams[] | select(.codec_type == "audio")][0] // {}) as $audio | [
		if (.streams | length) != 2 then "\(.streams | length) streams" else empty end,
		if [$video.codec_name, $video.profile, $video.pix_fmt] != ["h264", "High", "yuv420p"] then "video \($video.codec_name) \($video.profile) \($video.pix_fmt)" else empty end,
		if ($video.color_transfer | IN("smpte2084", "arib-std-b67")) then "HDR transfer \($video.color_transfer)" else empty end,
		if $video.width > 1920 or $video.height > 1080 then "\($video.width)x\($video.height)" else empty end,
		if [$audio.codec_name, $audio.profile, $audio.channels] != ["aac", "LC", 2] then "sound \($audio.codec_name) \($audio.profile) \($audio.channels) channels" else empty end,
		if (.format.tags // {} | keys - ["major_brand", "minor_version", "compatible_brands"]) != [] then "container tags \(.format.tags)" else empty end,
		(.streams[] | select((.tags // {} | keys - ["language", "handler_name", "vendor_id"]) != [] or .tags.language != "und" or (.tags.handler_name | IN("VideoHandler", "SoundHandler") | not)) | "\(.codec_type) tags \(.tags)")
	] | join(", ")' "$work_folder/probe.json")
	[ -z "$mismatches" ] || fail "the $trait share copy has $mismatches"
	jq -r --arg trait "$trait" --argjson milliseconds "$((converted_ms - posted_ms))" --arg rate_in_132 "$rate_in_132" '(.streams[] | select(.codec_type == "video")) as $video | (.format.duration | tonumber) as $length | ($milliseconds / 1000) as $seconds |
		"\($trait): H.264 High 8-bit \($video.width)x\($video.height) \($video.color_transfer // "untagged"), AAC-LC stereo, no tags; \($seconds | round) s of conversion for \($length | round) s, \($seconds / $length * 100 | round / 100) min/min (#132: \($rate_in_132))"' "$work_folder/probe.json"
}

share "4K SDR" "2160 SDR" 0.17
share "4K HDR" "2160p HDR10" 1.1

read -r token links_url <"$work_folder/links"
report='{"plays":1,"watchedSeconds":10,"listenedSeconds":0,"loops":0}'
status_of -d "$report" "https://$SHARE_HOSTNAME/$token/report" >"$work_folder/report-1" &
status_of -d "$report" "https://$SHARE_HOSTNAME/$token/report" >"$work_folder/report-2" &
wait
plays=$(link_of "$token" "$links_url" | jq -r '.counts.plays // 0')
[ "$(cat "$work_folder/report-1" "$work_folder/report-2")" = 204204 ] && [ "$plays" = 2 ] ||
	fail "two reports at once answered $(cat "$work_folder/report-1") and $(cat "$work_folder/report-2"), and $plays Plays counted"
echo "Two reports at once: both 204, 2 Plays counted"

while read -r token links_url; do
	curl -fsS -o /dev/null -X POST "$links_url/$token/revoke"
	until [ "$(link_of "$token" "$links_url" | jq -r .state)" = revoked ]; do sleep 0.5; done
	status=$(status_of "https://$SHARE_HOSTNAME/$token")
	[ "$status" = 404 ] || fail "a revoked link answers $status"
done <"$work_folder/links"
echo "Revoked: each link answers 404 on the next request"

attempts=0
until bucket_keys | comm -13 "$work_folder/keys-before" - >"$work_folder/keys-left" && [ ! -s "$work_folder/keys-left" ]; do
	attempts=$((attempts + 1))
	[ $attempts -lt 60 ] || fail "$(wc -l <"$work_folder/keys-left") objects the run made are left in the bucket"
	sleep 1
done
echo "Bucket: nothing the run made is left"
