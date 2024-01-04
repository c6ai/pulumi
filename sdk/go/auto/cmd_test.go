package auto

import (
	"context"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"testing"

	"github.com/blang/semver"
	"github.com/stretchr/testify/require"
)

func TestInstallDefaultRoot(t *testing.T) {
	t.Parallel()

	version := semver.Version{Major: 3, Minor: 98, Patch: 0}

	_, err := Install(context.Background(), Version(version))

	require.NoError(t, err)
	homeDir, err := os.UserHomeDir()
	require.NoError(t, err)
	pulumiBin := path.Join(homeDir, ".pulumi", "versions", version.String(), "bin", "pulumi")
	cmd := exec.Command(pulumiBin, "version")
	out, err := cmd.Output()
	require.NoError(t, err)
	require.Equal(t, "v3.98.0", strings.TrimSpace(string(out)))
}

func TestInstallTwice(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "automation-test-")
	require.NoError(t, err)
	defer os.RemoveAll(dir)
	version := semver.Version{Major: 3, Minor: 98, Patch: 0}

	_, err = Install(context.Background(), Root(dir), Version(version))

	require.NoError(t, err)
	pulumiPath := path.Join(dir, "bin", "pulumi")
	stat, err := os.Stat(pulumiPath)
	require.NoError(t, err)
	modTime1 := stat.ModTime()

	_, err = Install(context.Background(), Root(dir), Version(version))

	require.NoError(t, err)
	stat, err = os.Stat(pulumiPath)
	require.NoError(t, err)
	modTime2 := stat.ModTime()
	require.Equal(t, modTime1, modTime2)
}

func TestFixupPath(t *testing.T) {
	t.Parallel()

	env := fixupPath([]string{"FOO=bar"}, "/pulumi-root/")
	require.Contains(t, env, "PATH=/pulumi-root/bin")
}

func TestFixupPathExistingPath(t *testing.T) {
	t.Parallel()

	env := fixupPath([]string{"FOO=bar", "PATH=/usr/local/bin"}, "/pulumi-root")
	if runtime.GOOS == "windows" {
		require.Contains(t, env, "PATH=/pulumi-root/bin;/usr/local/bin")
	} else {
		require.Contains(t, env, "PATH=/pulumi-root/bin:/usr/local/bin")
	}
}

const (
	PARSE   = `Unable to parse`
	MAJOR   = `Major version mismatch.`
	MINIMUM = `Minimum version requirement failed.`
)

var minVersionTests = []struct {
	name           string
	currentVersion string
	expectedError  string
	optOut         bool
}{
	{
		"higher_major",
		"100.0.0",
		MAJOR,
		false,
	},
	{
		"lower_major",
		"1.0.0",
		MINIMUM,
		false,
	},
	{
		"higher_minor",
		"2.2.0",
		MINIMUM,
		false,
	},
	{
		"lower_minor",
		"2.1.0",
		MINIMUM,
		false,
	},
	{
		"equal_minor_higher_patch",
		"2.2.2",
		MINIMUM,
		false,
	},
	{
		"equal_minor_equal_patch",
		"2.2.1",
		MINIMUM,
		false,
	},
	{
		"equal_minor_lower_patch",
		"2.2.0",
		MINIMUM,
		false,
	},
	{
		"equal_minor_equal_patch_prerelease",
		// Note that prerelease < release so this case will error
		"2.21.1-alpha.1234",
		MINIMUM,
		false,
	},
	{
		"opt_out_of_check_would_fail_otherwise",
		"2.2.0",
		"",
		true,
	},
	{
		"opt_out_of_check_would_succeed_otherwise",
		"2.2.0",
		"",
		true,
	},
	{
		"unparsable_version",
		"invalid",
		PARSE,
		false,
	},
	{
		"opt_out_unparsable_version",
		"invalid",
		"",
		true,
	},
}

func TestMinimumVersion(t *testing.T) {
	t.Parallel()

	for _, tt := range minVersionTests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			minVersion := semver.Version{Major: 2, Minor: 21, Patch: 1}

			_, err := parseAndValidatePulumiVersion(minVersion, tt.currentVersion, tt.optOut)

			if tt.expectedError != "" {
				require.ErrorContains(t, err, tt.expectedError)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
