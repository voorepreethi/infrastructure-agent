// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package logs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/newrelic/infrastructure-agent/pkg/config"
	"gopkg.in/yaml.v2"
)

const (
	// FormatNative runs Fluent Bit from the customer's native YAML files plus the agent-managed output.
	FormatNative = "native"
	// FormatLegacy runs Fluent Bit from the config generated out of the logging.yml schema.
	FormatLegacy = "legacy"

	licenseKeyEnvVarRef = "${NR_LICENSE_KEY_ENV_VAR}"

	legacyTopLevelKey = "logs"
)

var (
	// ErrNoNativeFiles is returned in native mode when the logging configs folder has no native Fluent Bit file.
	ErrNoNativeFiles = errors.New("no native Fluent Bit config file found")
	// ErrLegacyWithNative is returned in native mode when legacy logging config is also present.
	ErrLegacyWithNative = errors.New("legacy logging config found")

	// nativeTopLevelKeys are the top level keys of a Fluent Bit YAML file.
	nativeTopLevelKeys = map[string]struct{}{ //nolint:gochecknoglobals
		"service":           {},
		"pipeline":          {},
		"parsers":           {},
		"multiline_parsers": {},
		"plugins":           {},
		"includes":          {},
		"env":               {},
		"customs":           {},
		"upstream_servers":  {},
	}
)

type fileKind int

const (
	// kindOther is an empty file, or one with no key we know of. It is ignored.
	kindOther fileKind = iota
	kindLegacy
	kindNative
)

// classifyYAML tells which flow a YAML file belongs to by its top level keys, not by its name or extension, so
// *.yml and *.yaml are both accepted for either flow.
func classifyYAML(content []byte) (fileKind, error) {
	var top map[string]interface{}
	if err := yaml.Unmarshal(content, &top); err != nil {
		return kindOther, fmt.Errorf("parsing YAML: %w", err)
	}

	_, isLegacy := top[legacyTopLevelKey]

	isNative := false

	for k := range top {
		if _, ok := nativeTopLevelKeys[k]; ok {
			isNative = true

			break
		}
	}

	switch {
	case isLegacy && isNative:
		return kindOther, fmt.Errorf("has both %q and Fluent Bit keys, split it into two files", legacyTopLevelKey)
	case isLegacy:
		return kindLegacy, nil
	case isNative:
		return kindNative, nil
	default:
		return kindOther, nil
	}
}

// ConfigFiles are the YAML files found in the logging configs folder, grouped by flow.
type ConfigFiles struct {
	Native []string
	Legacy []string
	// Ignored are files in the folder that are not used: a YAML file with none of the keys we know, or a file
	// whose extension is not .yml or .yaml. Empty files and *.example files are not listed.
	Ignored []string
}

// ScanConfigFiles lists the YAML files (*.yml, *.yaml) in the logging configs folder, top level only, and
// groups them by the flow they belong to. Both lists are sorted and hold absolute paths.
func (l *CfgLoader) ScanConfigFiles() (ConfigFiles, error) {
	var found ConfigFiles

	if l.config.ConfigsDir == "" {
		return found, nil
	}

	files, err := l.loadFilesFn(l.config.ConfigsDir)
	if err != nil {
		return found, fmt.Errorf("listing %s: %w", l.config.ConfigsDir, err)
	}

	for _, file := range files {
		if ext := strings.ToLower(filepath.Ext(file)); ext != ".yml" && ext != ".yaml" {
			if ext != ".example" {
				if abs, aErr := filepath.Abs(file); aErr == nil {
					found.Ignored = append(found.Ignored, abs)
				}
			}

			continue
		}

		content, rErr := os.ReadFile(file)
		if rErr != nil {
			return found, fmt.Errorf("reading %s: %w", file, rErr)
		}

		kind, cErr := classifyYAML(content)
		if cErr != nil {
			return found, fmt.Errorf("%s: %w", file, cErr)
		}

		abs, aErr := filepath.Abs(file)
		if aErr != nil {
			return found, fmt.Errorf("resolving %s: %w", file, aErr)
		}

		switch kind {
		case kindNative:
			found.Native = append(found.Native, abs)
		case kindLegacy:
			found.Legacy = append(found.Legacy, abs)
		case kindOther:
			if len(bytes.TrimSpace(content)) > 0 {
				found.Ignored = append(found.Ignored, abs)
			}
		}
	}

	sort.Strings(found.Native)
	sort.Strings(found.Legacy)
	sort.Strings(found.Ignored)

	return found, nil
}

// ResolveFormat decides which configuration format drives Fluent Bit. Native is opt-in: only an explicit
// logging_config_format of "native" selects it, so hosts upgraded from older agents, which never had the
// setting, keep running the legacy flow. nativeSupported is only called for native; it fails when the
// installed Fluent Bit cannot run the native config.
func (l *CfgLoader) ResolveFormat(nativeSupported func() error) (string, error) {
	switch strings.ToLower(strings.TrimSpace(l.config.ConfigFormat)) {
	case FormatNative:
		if err := nativeSupported(); err != nil {
			return "", fmt.Errorf("logging_config_format is %q but %w", FormatNative, err)
		}

		return FormatNative, nil
	case FormatLegacy, "":
		l.warnIfNativeFilesIgnored()

		return FormatLegacy, nil
	default:
		return "", fmt.Errorf("invalid logging_config_format %q, expected %q or %q",
			l.config.ConfigFormat, FormatNative, FormatLegacy)
	}
}

// warnIfNativeFilesIgnored tells the customer when native files exist but the format is not native.
func (l *CfgLoader) warnIfNativeFilesIgnored() {
	files, err := l.ScanConfigFiles()
	if err != nil || len(files.Native) == 0 {
		return
	}

	loaderLogger.
		WithField("files", files.Native).
		Warn("Native Fluent Bit config files found but ignored, because logging_config_format is not set to " +
			"\"native\". Legacy logging config keeps running as before.")
}

type nativeProcessors struct {
	Logs []map[string]interface{} `yaml:"logs"`
}

type nativeOutput struct {
	Name              string           `yaml:"name"`
	Match             string           `yaml:"match"`
	LicenseKey        string           `yaml:"licensekey,omitempty"`
	Endpoint          string           `yaml:"endpoint,omitempty"`
	Proxy             string           `yaml:"proxy,omitempty"`
	IgnoreSystemProxy bool             `yaml:"ignoresystemproxy,omitempty"`
	CABundleFile      string           `yaml:"cabundlefile,omitempty"`
	CABundleDir       string           `yaml:"cabundledir,omitempty"`
	ValidateProxyCert *bool            `yaml:"validateproxycerts,omitempty"`
	RetryLimit        string           `yaml:"retry_limit,omitempty"`
	HTTPClientTimeout string           `yaml:"httpclienttimeout,omitempty"`
	SendMetrics       bool             `yaml:"sendmetrics,omitempty"`
	Processors        nativeProcessors `yaml:"processors"`
}

type nativePipeline struct {
	Outputs []nativeOutput `yaml:"outputs"`
}

// nativeConfig is the single file Fluent Bit is launched against: it includes every customer native file and
// adds the New Relic output and enrichment. Fluent Bit merges the pipelines of all included files with it.
type nativeConfig struct {
	Includes []string       `yaml:"includes"`
	Pipeline nativePipeline `yaml:"pipeline"`
}

type nativeIncludesOnly struct {
	Includes []string `yaml:"includes"`
}

// rootNativeFiles drops the native files that another native file already includes. Fluent Bit aborts when a
// file is included twice, so the agent must only include the roots and leave the rest to the customer's own
// includes. It also returns the dropped files, for logging.
func rootNativeFiles(files []string) (roots, included []string) {
	includedSet := make(map[string]struct{})

	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			continue
		}

		var inc nativeIncludesOnly
		if yaml.Unmarshal(content, &inc) != nil {
			continue
		}

		for _, pattern := range inc.Includes {
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(filepath.Dir(file), pattern)
			}

			matches, err := filepath.Glob(pattern)
			if err != nil || len(matches) == 0 {
				matches = []string{pattern}
			}

			for _, m := range matches {
				includedSet[filepath.Clean(m)] = struct{}{}
			}
		}
	}

	for _, file := range files {
		if _, ok := includedSet[filepath.Clean(file)]; ok {
			included = append(included, file)
		} else {
			roots = append(roots, file)
		}
	}

	// every file is included by another one: a cycle, let Fluent Bit report it.
	if len(roots) == 0 {
		return files, nil
	}

	return roots, included
}

// BuildNative renders the config Fluent Bit is launched against in native mode, and returns it with the
// customer files it includes. It fails if there is no native file, or if legacy logging config is also
// present, because that legacy config would otherwise be dropped silently.
func (l *CfgLoader) BuildNative() (content []byte, includes []string, err error) {
	files, err := l.ScanConfigFiles()
	if err != nil {
		return nil, nil, fmt.Errorf("scanning logging configs: %w", err)
	}

	if len(files.Legacy) > 0 {
		return nil, nil, fmt.Errorf("%w: %s. Remove them or set logging_config_format to %q",
			ErrLegacyWithNative, strings.Join(files.Legacy, ", "), FormatLegacy)
	}

	if len(files.Ignored) > 0 {
		loaderLogger.WithField("files", files.Ignored).
			Warn("Files in the logging configs folder are not used: no Fluent Bit top level key was found, " +
				"or the extension is not .yml or .yaml. Check for typos.")
	}

	if len(files.Native) == 0 {
		return nil, nil, fmt.Errorf("%w in %s", ErrNoNativeFiles, l.config.ConfigsDir)
	}

	agentGUID := l.agentIDFn().GUID // blocks until ID is available
	_, shortHostName, qErr := l.hostnameResolver.Query()

	if qErr != nil {
		loaderLogger.Debug("Could not determine hostname.")
	}

	roots, alreadyIncluded := rootNativeFiles(files.Native)
	if len(alreadyIncluded) > 0 {
		loaderLogger.WithField("files", alreadyIncluded).
			Debug("Native files already included by another native file are not included again.")
	}

	cfg := nativeConfig{
		Includes: roots,
		Pipeline: nativePipeline{
			Outputs: []nativeOutput{nativeOutputConfig(&l.config, agentGUID.String(), shortHostName)},
		},
	}

	content, err = yaml.Marshal(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("rendering native config: %w", err)
	}

	return content, roots, nil
}

func nativeOutputConfig(cfg *config.LogForward, entityGUID, hostname string) nativeOutput {
	out := nativeOutput{
		Name:              "newrelic",
		Match:             "*",
		LicenseKey:        licenseKeyEnvVarRef,
		Endpoint:          nativeEndpoint(cfg),
		Proxy:             cfg.ProxyCfg.Proxy,
		IgnoreSystemProxy: cfg.ProxyCfg.IgnoreSystemProxy,
		CABundleFile:      cfg.ProxyCfg.CABundleFile,
		CABundleDir:       cfg.ProxyCfg.CABundleDir,
		RetryLimit:        cfg.RetryLimit,
		HTTPClientTimeout: cfg.HTTPClientTimeout,
		SendMetrics:       cfg.FluentBitVerbose,
		Processors: nativeProcessors{Logs: []map[string]interface{}{
			// Output-stage processors run after the customer's input processors, so these always win.
			{"name": "content_modifier", "action": "upsert", "key": rAttEntityGUID, "value": entityGUID},
			{"name": "record_modifier", "record": []string{
				rAttHostname + " " + hostname,
				rAttPluginType + " " + logRecordModifierSource,
			}},
		}},
	}

	if !cfg.ProxyCfg.ValidateCerts {
		validate := false
		out.ValidateProxyCert = &validate
	}

	return out
}

// nativeEndpoint mirrors the endpoint selection used for the legacy generated output.
func nativeEndpoint(cfg *config.LogForward) string {
	return newNROutput(cfg).Endpoint
}
