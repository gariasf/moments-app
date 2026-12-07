#!/bin/sh
set -eu

failed=0
same() {
	pin=$1 first_file='' first_value=''
	shift
	while [ $# -gt 0 ]; do
		values=$(sed -n -E "s#.*$2.*#\\1#p" "$1")
		[ -n "$values" ] || { echo "$pin: not found in $1" >&2; failed=1; }
		for value in $values; do
			if [ -z "$first_value" ]; then
				first_file=$1 first_value=$value
			elif [ "$value" != "$first_value" ]; then
				echo "$pin: $first_file has $first_value, $1 has $value" >&2
				failed=1
			fi
		done
		shift 2
	done
}

same FFmpeg Dockerfile 'ffmpeg=([^ ]+)' .github/workflows/ci.yml 'ffmpeg=([^ ]+)' web/checks/harness.mjs 'FFMPEG_VERSION = "([^"]+)"'
same Debian Dockerfile '(debian:[^ ]+)' .github/workflows/ci.yml '(debian:[^ ]+)' web/checks/harness.mjs '"(debian:[^"]+)"'
same Node Dockerfile 'FROM node:([^@]+)@' .github/workflows/ci.yml 'node-version: ([^ ]+)'
same Go Dockerfile 'FROM golang:([^@]+)@' go.mod 'go ([0-9.]+)'
same 'Go image' Dockerfile 'FROM (golang:[^ ]+)'
same 'VA-API driver' Dockerfile 'intel-media-va-driver=([^ ]+)' umbrel/host-run.sh '/iHD-([^ ]+)' umbrel/host-run.sh 'intel-media-va-driver_([^_]+)_'
exit $failed
