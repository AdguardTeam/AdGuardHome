#!/bin/sh

# Common script helpers
#
# This file contains common script helpers.  It should be sourced in scripts
# right after the initial environment processing.

# This comment is used to simplify checking local copies of the script.  Bump
# this number every time a significant change is made to this script.
#
# AdGuard-Project-Version: 7

# Deferred helpers

# TODO(f.setrakov): Consider removing.
not_found_msg='
looks like a binary not found error.
make sure you have installed the linter binaries.
'
readonly not_found_msg

not_found() {
	if [ "$?" -eq '127' ]; then
		# Code 127 is the exit status a shell uses when a command or a file is
		# not found, according to the Bash Hackers wiki.
		#
		# See https://wiki.bash-hackers.org/dict/terms/exit_status.
		echo "$not_found_msg" 1>&2
	fi
}
trap not_found EXIT

# Helpers

# run_linter runs the given linter with two additions:
#
# 1.  If the first argument is "-e", run_linter exits with a nonzero exit code
#     if there is anything in the command's combined output.
#
# 2.  In any case, run_linter adds the program's name to its combined output.
run_linter() (
	set +e

	if [ "${VERBOSE:-0}" -lt '2' ]; then
		set +x
	fi

	cmd="${1:?run_linter: provide a command}"
	shift

	exit_on_output='0'
	if [ "$cmd" = '-e' ]; then
		exit_on_output='1'
		cmd="${1:?run_linter: provide a command}"
		shift
	fi

	readonly cmd

	output="$("$cmd" "$@" 2>&1)"
	exitcode="$?"

	readonly output

	if [ "$output" != '' ]; then
		# Print the correct prefix for linter output.  For example, print the
		# tool name for a "go tool" call, or "vet" for a "go vet" call.
		prefix="$cmd"
		if [ "$#" -ge '3' ] && [ "$1" = 'tool' ]; then
			prefix="$2"
		elif [ "$#" -ge '2' ] && [ "$1" = 'vet' ]; then
			prefix="$1"
		fi

		readonly prefix

		echo "$output" | sed -e "s/^/${prefix}: /"

		if [ "$exitcode" -eq '0' ] && [ "$exit_on_output" -eq '1' ]; then
			exitcode='1'
		fi
	fi

	return "$exitcode"
)

# find_with_ignore is a wrapper around find that does not descend into ignored
# directories, such as ./tmp/.
#
# NOTE:  The arguments must contain one of -exec, -ok, or -print; see
# https://pubs.opengroup.org/onlinepubs/9799919799/utilities/find.html.
#
# TODO(a.garipov):  Find a way to integrate the entire gitignore, including the
# global one, without using git, as .git is not copied into the build container.
#
# Keep in sync with .gitignore.
find_with_ignore() {
	find . \
		'(' \
		-type 'd' \
		'(' \
		-name '.git' \
		-o -path '/agh-backup' \
		-o -path './bin' \
		-o -path './build' \
		-o -path './client_v2/blob-report' \
		-o -path './client_v2/playwright-report' \
		-o -path './client_v2/playwright/.cache' \
		-o -path './client_v2/storybook-static' \
		-o -path './client_v2/test-results' \
		-o -path './data' \
		-o -path './dist' \
		-o -path './launchpad_credentials' \
		-o -path './snapcraft_login' \
		-o -name 'node_modules' \
		-o -name 'test-reports' \
		-o -name 'tmp' \
		')' \
		-prune \
		')' \
		-o \
		"$@" \
		;
}
