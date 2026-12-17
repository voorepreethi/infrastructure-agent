// Copyright 2026 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package logs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/newrelic/infrastructure-agent/pkg/config"
	"gopkg.in/yaml.v2"
)

const (
	// FormatNative runs Fluent Bit from the customer's native YAML file plus the agent-managed output.
	FormatNative = "native"
	// FormatLegacy runs Fluent Bit from the config generated out of the logging.yml schema.
	FormatLegacy = "legacy"

	// NativeBaseFileName is the customer-owned Fluent Bit YAML file, located in the logging configs dir.
	NativeBaseFileName = "fluent-bit.yaml"
	// NativeEntryFileName is the agent-owned file Fluent Bit is launched against.
	NativeEntryFileName = "entry.yaml"
	// NativeManagedFileName is the agent-owned file holding the New Relic output and enrichment.
	NativeManagedFileName = "managed.yaml"

	licenseKeyEnvVarRef = "${NR_LICENSE_KEY_ENV_VAR}"
)

// NativeBaseFile returns the path of the customer-owned native Fluent Bit file.
func (l *CfgLoader) NativeBaseFile() string {
	return filepath.Join(l.config.ConfigsDir, NativeBaseFileName)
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
	case FormatLegacy:
		return FormatLegacy, nil
	case "":
		l.warnIfNativeFileIgnored()

		return FormatLegacy, nil
	default:
		return "", fmt.Errorf("invalid logging_config_format %q, expected %q or %q",
			l.config.ConfigFormat, FormatNative, FormatLegacy)
	}
}

// warnIfNativeFileIgnored tells the customer when the native file exists but the format was not set to native.
func (l *CfgLoader) warnIfNativeFileIgnored() {
	if _, err := os.Stat(l.NativeBaseFile()); err == nil {
		loaderLogger.
			WithField("file", l.NativeBaseFile()).
			Warn("Native Fluent Bit config file found but ignored, because logging_config_format is not set to " +
				"\"native\". If this is an existing logging.yml-style config, nothing needs to change.")
	}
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

type nativeManaged struct {
	Pipeline struct {
		Outputs []nativeOutput `yaml:"outputs"`
	} `yaml:"pipeline"`
}

type nativeEntry struct {
	Includes []string `yaml:"includes"`
}

// BuildNative renders the agent-owned files for native mode: the entry file Fluent Bit is launched against,
// and the managed file with the New Relic output and the enrichment. managedFile is the absolute path the
// managed content is going to be written to, so the entry file can include it.
func (l *CfgLoader) BuildNative(managedFile string) (entry []byte, managed []byte, err error) {
	baseFile, err := filepath.Abs(l.NativeBaseFile())
	if err != nil {
		return nil, nil, fmt.Errorf("resolving native base file path: %w", err)
	}

	if _, err = os.Stat(baseFile); err != nil {
		return nil, nil, fmt.Errorf("native Fluent Bit config not readable: %w", err)
	}

	agentGUID := l.agentIDFn().GUID // blocks until ID is available
	_, shortHostName, qErr := l.hostnameResolver.Query()
	if qErr != nil {
		loaderLogger.Debug("Could not determine hostname.")
	}

	managed, err = yaml.Marshal(nativeManagedConfig(&l.config, agentGUID.String(), shortHostName))
	if err != nil {
		return nil, nil, fmt.Errorf("rendering managed config: %w", err)
	}

	entry, err = yaml.Marshal(nativeEntry{Includes: []string{baseFile, managedFile}})
	if err != nil {
		return nil, nil, fmt.Errorf("rendering entry config: %w", err)
	}

	return entry, managed, nil
}

func nativeManagedConfig(cfg *config.LogForward, entityGUID, hostname string) nativeManaged {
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

	var managed nativeManaged
	managed.Pipeline.Outputs = []nativeOutput{out}

	return managed
}

// nativeEndpoint mirrors the endpoint selection used for the legacy generated output.
func nativeEndpoint(cfg *config.LogForward) string {
	return newNROutput(cfg).Endpoint
}
