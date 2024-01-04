// Copyright 2016-2020, Pulumi Corporation.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package auto

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"

	"github.com/blang/semver"
	"github.com/pulumi/pulumi/sdk/v3/go/common/slice"
	"github.com/pulumi/pulumi/sdk/v3/go/common/util/httputil"
	"github.com/pulumi/pulumi/sdk/v3/go/common/version"
)

const unknownErrorCode = -2

// PulumiCommand manages the Pulumi CLI and runs operations.
type PulumiCommand interface {
	Run(ctx context.Context,
		workdir string,
		stdin io.Reader,
		additionalOutput []io.Writer,
		additionalErrorOutput []io.Writer,
		additionalEnv []string,
		args ...string) (string, string, int, error)
	Version() semver.Version
}

type pulumiCommand struct {
	version semver.Version
	root    string
	command string
}

// NewPulumiCommand creates a new PulumiCommand instance that uses a local CLI
// installation. PulumiCommandOptions can be used to configure things like the
// the installation root or validate the version.
// By default the pulumi binary found in $PATH is used.
func NewPulumiCommand(opts ...PulumiCommandOption) (PulumiCommand, error) {
	pOpts := &pulumiCommandOptions{}
	for _, opt := range opts {
		opt.applyPulumiCommandOption(pOpts)
	}

	command := "pulumi"
	if pOpts.root != "" {
		command = path.Join(pOpts.root, "bin", "pulumi")
	}

	cmd := exec.Command(command, "version")
	out, err := cmd.Output()
	if err != nil {
		return pulumiCommand{}, err
	}
	currentVersion := strings.TrimSpace(string(out))
	version, err := parseAndValidatePulumiVersion(minimumVersion, currentVersion, pOpts.skipVersionCheck)
	if err != nil {
		return pulumiCommand{}, err
	}

	return pulumiCommand{
		version: version,
		root:    pOpts.root,
		command: command,
	}, nil
}

// Install downloads and installs the Pulumi CLI. By default the CLI version
// matching the current SDK release is installed in
// $HOME/.pulumi/versions/$VERSION. Use the PulumiCommandOption `Root` to
// specify a different directory, and the `Version` option to install a custom
// version.
func Install(ctx context.Context, opts ...PulumiCommandOption) (PulumiCommand,
	error,
) {
	pOpts := &pulumiCommandOptions{}
	for _, opt := range opts {
		opt.applyPulumiCommandOption(pOpts)
	}
	err := pOpts.applyDefaults()
	if err != nil {
		return pulumiCommand{}, err
	}
	fullOpts := []PulumiCommandOption{Root(pOpts.root), Version(pOpts.version), skipVersionCheck(pOpts.skipVersionCheck)}
	pulumi, err := NewPulumiCommand(fullOpts...)
	if err == nil {
		// Found an installation and it satisfies the version requirement
		return pulumi, nil
	}
	if runtime.GOOS == "windows" {
		if err := installWindows(ctx, pOpts.version, pOpts.root); err != nil {
			return pulumiCommand{}, err
		}
	} else {
		if err := installPosix(ctx, pOpts.version, pOpts.root); err != nil {
			return pulumiCommand{}, err
		}
	}
	return NewPulumiCommand(fullOpts...)
}

func installWindows(ctx context.Context, version semver.Version, root string) error {
	// TODO:
	return fmt.Errorf("not implemented")
}

func installPosix(ctx context.Context, version semver.Version, root string) error {
	// TODO: https://get.pulumi.com/install.sh
	url := "https://get.pulumi-staging.io/install.sh"
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := httputil.DoWithRetry(req, http.DefaultClient)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	scriptData, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "install.ps1")
	if err != nil {
		return err
	}
	scriptPath := tmp.Name()
	defer os.Remove(scriptPath)
	// The permissions here are ignored because the tmp file already exists.
	// We need to explicitly call chmod below to set the desired permissions.
	err = os.WriteFile(scriptPath, scriptData, 0o600)
	if err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	err = os.Chmod(scriptPath, 0o700)
	if err != nil {
		return err
	}
	args := []string{
		"--no-edit-path",
		"--install-root", root,
		"--version", version.String(),
	}
	cmd := exec.CommandContext(ctx, scriptPath, args...)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("installation failed with %w: %s", err, out)
	}
	return nil
}

// Run executes a command.
func (p pulumiCommand) Run(ctx context.Context,
	workdir string,
	stdin io.Reader,
	additionalOutput []io.Writer,
	additionalErrorOutput []io.Writer,
	additionalEnv []string,
	args ...string,
) (string, string, int, error) {
	// all commands should be run in non-interactive mode.
	// this causes commands to fail rather than prompting for input (and thus hanging indefinitely)
	args = withNonInteractiveArg(args)
	cmd := exec.CommandContext(ctx, p.command, args...) // #nosec G204
	cmd.Dir = workdir
	env := append(os.Environ(), additionalEnv...)
	if p.root != "" {
		env = fixupPath(env, p.root)
	}
	cmd.Env = env

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	additionalOutput = append(additionalOutput, &stdout)
	additionalErrorOutput = append(additionalErrorOutput, &stderr)
	cmd.Stdout = io.MultiWriter(additionalOutput...)
	cmd.Stderr = io.MultiWriter(additionalErrorOutput...)
	cmd.Stdin = stdin

	code := unknownErrorCode
	err := cmd.Run()
	if exitError, ok := err.(*exec.ExitError); ok {
		code = exitError.ExitCode()
	} else if err == nil {
		// If there was no error then the exit code was 0
		code = 0
	}
	return stdout.String(), stderr.String(), code, err
}

// The version of the current Pulumi installation.
func (p pulumiCommand) Version() semver.Version {
	return p.version
}

type pulumiCommandOptions struct {
	version          semver.Version
	root             string
	skipVersionCheck bool
}

// PulumiCommandOption is used configure a PulumiCommand at initialization and
// installation time.
type PulumiCommandOption interface {
	applyPulumiCommandOption(*pulumiCommandOptions)
}

type pulumiCommandOption func(*pulumiCommandOptions)

func (o pulumiCommandOption) applyPulumiCommandOption(opts *pulumiCommandOptions) {
	o(opts)
}

// Version is the version to install or validate.
func Version(version semver.Version) PulumiCommandOption {
	return pulumiCommandOption(func(o *pulumiCommandOptions) {
		o.version = version
	})
}

// Root is directory where to install or get the Pulumi binary.
func Root(root string) PulumiCommandOption {
	return pulumiCommandOption(func(o *pulumiCommandOptions) {
		o.root = root
	})
}

// skipVersionCheck is used to disable the validation of the found Pulumi binary.
func skipVersionCheck(skip bool) PulumiCommandOption {
	return pulumiCommandOption(func(o *pulumiCommandOptions) {
		o.skipVersionCheck = skip
	})
}

// applyDefaults sets default values for root and version if none have been
// specified. Version defaults to the CLI version matching the current SDK
// release. Root defaults to $HOME/.pulumi/versions/$VERSION.
func (opts *pulumiCommandOptions) applyDefaults() error {
	if opts.version.EQ(semver.Version{}) {
		defaultVersion, err := semver.Parse(version.Version)
		if err != nil {
			return err
		}
		opts.version = defaultVersion
	}
	if opts.root == "" {
		// If no root was specified, we default to $HOME/.pulumi/versions/$VERSION
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		opts.root = path.Join(home, ".pulumi", "versions", opts.version.String())
	}
	return nil
}

func withNonInteractiveArg(args []string) []string {
	out := slice.Prealloc[string](len(args))
	seen := false
	for _, a := range args {
		out = append(out, a)
		if a == "--non-interactive" {
			seen = true
		}
	}
	if !seen {
		out = append(out, "--non-interactive")
	}
	return out
}

// fixupPath returns a new copy of `env` that includes a `PATH` entry that
// points to the pulumi installation root.
func fixupPath(env []string, root string) []string {
	newEnv := make([]string, len(env))
	copy(newEnv, env)
	sep := ":"
	if runtime.GOOS == "windows" {
		sep = ";"
	}
	pathIndex := -1
	for i, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			pathIndex = i
			break
		}
	}
	pulumiPath := path.Join(root, "bin")
	if pathIndex >= 0 {
		envPath := pulumiPath
		currentPath := strings.TrimPrefix(env[pathIndex], "PATH=")
		if currentPath != "" {
			envPath = pulumiPath + sep + currentPath
		}
		newEnv[pathIndex] = fmt.Sprintf("PATH=%s", envPath)
	} else {
		newEnv = append(newEnv, fmt.Sprintf("PATH=%s", pulumiPath))
	}
	return newEnv
}

//nolint:lll
func parseAndValidatePulumiVersion(minVersion semver.Version, currentVersion string, optOut bool) (semver.Version, error) {
	version, err := semver.ParseTolerant(currentVersion)
	if err != nil && !optOut {
		return semver.Version{}, fmt.Errorf("Unable to parse Pulumi CLI version (skip with %s=true): %w", skipVersionCheckVar, err)
	}
	if optOut {
		return version, nil
	}
	if minVersion.Major < version.Major {
		return semver.Version{}, fmt.Errorf("Major version mismatch. You are using Pulumi CLI version %s with Automation SDK v%v. Please update the SDK.", currentVersion, minVersion.Major) //nolint
	}
	if minVersion.GT(version) {
		return semver.Version{}, fmt.Errorf("Minimum version requirement failed. The minimum CLI version requirement is %s, your current CLI version is %s. Please update the Pulumi CLI.", minimumVersion, currentVersion) //nolint
	}
	return version, nil
}
