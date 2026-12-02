//go:build linux && !android

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// The script is fixed; paths and sizes are passed as arguments, not shell
// code. Only this short-lived helper runs as root. No GUI, archive extraction,
// or relaunch runs with elevated privileges.
//
// Arguments: target, size of the new binary and, optionally, size of the new
// meronpan-bergamot helper. stdin carries the helper (if any) followed by the
// binary. Nothing is moved into place unless both arrived at their exact sizes.
const policyKitUpdateScript = `set -eu
PATH=/usr/bin:/bin
export PATH
staging=
helper_staging=
finish() {
    status=$?
    trap - 0
    if [ -n "$staging" ]; then
        rm -f -- "$staging" || :
    fi
    if [ -n "$helper_staging" ]; then
        rm -f -- "$helper_staging" || :
    fi
    # Reserve these statuses for pkexec's authorization failures.
    case "$status" in 126|127) status=1 ;; esac
    exit "$status"
}
trap finish 0
trap 'exit 1' HUP INT TERM
is_size() {
    case "$1" in ''|*[!0-9]*) return 1 ;; esac
}
target=$1
size=$2
helper_size=${3:-}
if ! is_size "$size" || { [ -n "$helper_size" ] && ! is_size "$helper_size"; }; then
    echo 'Invalid update payload size.' >&2
    exit 1
fi
if [ ! -f "$target" ] || [ -L "$target" ]; then
    echo 'The installed application is no longer a regular file.' >&2
    exit 1
fi
parent=${target%/*}
helper=$parent/meronpan-bergamot
if [ -n "$helper_size" ]; then
    if [ -L "$helper" ] || { [ -e "$helper" ] && [ ! -f "$helper" ]; }; then
        echo 'The installed translation helper is not a regular file.' >&2
        exit 1
    fi
    helper_staging=$(mktemp "$parent/.meronpan-bergamot-update-XXXXXXXXXX")
    head -c "$helper_size" > "$helper_staging"
fi
staging=$(mktemp "$parent/.meronpan-update-XXXXXXXXXX")
cat > "$staging"
if [ "$(wc -c < "$staging")" -ne "$size" ]; then
    echo 'The update payload is incomplete.' >&2
    exit 1
fi
if [ -n "$helper_staging" ] && [ "$(wc -c < "$helper_staging")" -ne "$helper_size" ]; then
    echo 'The update payload is incomplete.' >&2
    exit 1
fi
chown --reference="$target" -- "$staging"
chmod 755 -- "$staging"
if [ -n "$helper_staging" ]; then
    chown --reference="$target" -- "$helper_staging"
    chmod 755 -- "$helper_staging"
    mv -fT -- "$helper_staging" "$helper"
    helper_staging=
fi
mv -fT -- "$staging" "$target"
`

func installWithPolicyKit(payload, helperPayload, target string) error {
	if !filepath.IsAbs(target) {
		return fmt.Errorf("update: installation path must be absolute: %s", target)
	}
	pkexec, err := exec.LookPath("pkexec")
	if err != nil {
		return fmt.Errorf("update: administrator authorization requires PolicyKit (pkexec); install it or install the update manually: %w", err)
	}
	input, err := os.Open(payload)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	args := []string{"--disable-internal-agent", "/bin/sh", "-c", policyKitUpdateScript, "meronpan-update", target, strconv.FormatInt(info.Size(), 10)}
	var stdin io.Reader = input
	if helperPayload != "" {
		helper, err := os.Open(helperPayload)
		if err != nil {
			return err
		}
		defer helper.Close()
		helperInfo, err := helper.Stat()
		if err != nil {
			return err
		}
		args = append(args, strconv.FormatInt(helperInfo.Size(), 10))
		stdin = io.MultiReader(helper, input)
	}

	// Disable pkexec's textual fallback so authentication cannot consume the
	// binary stream on stdin or hang unseen.
	cmd := exec.Command(pkexec, args...)
	cmd.Stdin = stdin
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if exit, ok := err.(*exec.ExitError); ok {
		switch exit.ExitCode() {
		case 126:
			return fmt.Errorf("update: administrator authorization was cancelled; retry the update to try again")
		case 127:
			return fmt.Errorf("update: administrator authorization was denied or could not be obtained; check administrator permissions and the desktop PolicyKit authentication agent, or install the update manually: %s", strings.TrimSpace(string(output)))
		}
	}
	return fmt.Errorf("update: administrator update failed: %w: %s", err, strings.TrimSpace(string(output)))
}
