// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package v4

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/newrelic/infrastructure-agent/internal/integrations/v4/executor"
	"github.com/newrelic/infrastructure-agent/pkg/integrations/v4/logs"
)

const (
	// Native config needs YAML pipelines with processors, available since Fluent Bit 3.2.
	nativeMinMajor = 3
	nativeMinMinor = 2

	// Fluent Bit picks YAML or classic by the file extension, so the temp file has to end in .yaml. The name still
	// starts with fbConfigTempFilePrefix, so it is pruned together with the classic temp files.
	nativeTempFilePattern = fbConfigTempFilePrefix + "*.yaml"
	fbCommandTimeout      = 15 * time.Second
)

var fbVersionRegex = regexp.MustCompile(`[vV](\d+)\.(\d+)`)

// parseFluentBitVersion extracts major and minor from `fluent-bit --version` output, e.g. "Fluent Bit v5.1.5".
func parseFluentBitVersion(output string) (int, int, error) {
	m := fbVersionRegex.FindStringSubmatch(output)
	if m == nil {
		return 0, 0, fmt.Errorf("cannot find a Fluent Bit version in %q", strings.TrimSpace(output))
	}

	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])

	return major, minor, nil
}

// checkNativeSupport returns an error unless the installed Fluent Bit can run the native YAML config.
func checkNativeSupport(fbPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), fbCommandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, fbPath, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("cannot determine the Fluent Bit version: %w", err)
	}

	major, minor, err := parseFluentBitVersion(string(out))
	if err != nil {
		return err
	}

	if major < nativeMinMajor || (major == nativeMinMajor && minor < nativeMinMinor) {
		return fmt.Errorf("Fluent Bit %d.%d is older than %d.%d, which native config requires",
			major, minor, nativeMinMajor, nativeMinMinor)
	}

	return nil
}

// buildNativeExecutor writes the agent-generated native config to one temp file, validates it with a Fluent Bit
// dry run, and prepares the process that runs against it. The temp file is created and pruned like the classic one.
func buildNativeExecutor(fbIntCfg fBSupervisorConfig, cfgLoader *logs.CfgLoader) (Executor, error) {
	content, customerFiles, err := cfgLoader.BuildNative()
	if err != nil {
		return nil, err
	}

	cfgTmpPath, err := saveToTempFileWithPattern(fbIntCfg.ConfTemporaryFolder, nativeTempFilePattern, content)
	if err != nil {
		return nil, fmt.Errorf("failed to create temporary native fluent-bit config file: %w", err)
	}

	removed, err := removeFbConfigTempFiles(fbIntCfg.ConfTemporaryFolder, MaxNumberOfFbConfigTempFiles)
	if err != nil {
		sFBLogger.WithError(err).Warn("Failed removing config temp files.")
	}

	for _, file := range removed {
		sFBLogger.Debugf("Removed %s config temp file.", file)
	}

	sFBLogger.
		WithField("config", cfgTmpPath).
		WithField("customer_files", customerFiles).
		Info("Using native Fluent Bit configuration.")

	args := fbIntCfg.baseArgs(cfgTmpPath)
	env := map[string]string{"NR_LICENSE_KEY_ENV_VAR": cfgLoader.GetLicenseKey()}

	if err = fbDryRun(args, env); err != nil {
		return nil, err
	}

	if fbIntCfg.FluentBitVerbose {
		args = append(args, "-vv")
	}

	fbExecutor := executor.FromCmdSlice(args, &executor.Config{
		IntegrationName: "fluent-bit",
		Environment:     env,
	})

	return &fbExecutor, nil
}

// fbDryRun makes Fluent Bit validate the config without starting the pipeline, so a bad customer file is
// reported once instead of ending in a start/crash loop. It does not catch every problem: invalid values and
// missing paths are only detected at runtime.
func fbDryRun(args []string, env map[string]string) error {
	ctx, cancel := context.WithTimeout(context.Background(), fbCommandTimeout)
	defer cancel()

	//nolint:gosec // args are built by the agent from its own configuration.
	cmd := exec.CommandContext(ctx, args[0], append(append([]string{}, args[1:]...), "--dry-run")...)
	cmd.Env = os.Environ()

	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("native Fluent Bit config is invalid, not starting: %w: %s", err, strings.TrimSpace(out.String()))
	}

	return nil
}
