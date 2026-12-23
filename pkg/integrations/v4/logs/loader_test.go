// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package logs

import (
	"errors"
	"io/ioutil"
	"os"
	"path/filepath"
	"testing"

	"github.com/newrelic/infrastructure-agent/pkg/config"
	"github.com/newrelic/infrastructure-agent/pkg/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	dbDbPath = filepath.Join("/var/db/newrelic-infra/newrelic-integrations/logging", "fb.db")
	// inputs
	disabledTroubleshootCfg = config.Troubleshoot{}

	hostnameProvider = &mockHostnameResolver{}
	_, hostName, _   = hostnameProvider.Query()

	// Expected struct results
	fbCfgOutput = FBCfgOutput{
		Name:        "newrelic",
		Match:       "*",
		LicenseKey:  "license",
		SendMetrics: false,
	}
	fbCfgEntityDecoration = FBCfgFilter{
		Name:  "record_modifier",
		Match: "*",
		Records: map[string]string{
			"entity.guid.INFRA": "FOOBAR",
			"plugin.type":       logRecordModifierSource,
			"hostname":          hostName,
		}, // see idnProvide below
	}
	idnProvide = func() entity.Identity {
		return entity.Identity{
			ID:   13,
			GUID: "FOOBAR",
		}
	}
)

func TestCfgLoader_LoadAll(t *testing.T) {
	validContent := `
logs:
  - name: foo
    file: /file/path
`
	emptyCfg := FBCfg{}
	expectedCfg := FBCfg{
		Inputs: []FBCfgInput{
			{
				Name:           "tail",
				Tag:            "foo",
				Path:           "/file/path",
				BufferMaxSize:  "128k",
				MemBufferLimit: "16384k",
				DB:             dbDbPath,
				SkipLongLines:  "On",
				PathKey:        "filePath",
			},
		},
		Filters: []FBCfgFilter{
			{
				Name:  "record_modifier",
				Match: "foo",
				Records: map[string]string{
					"fb.input": "tail",
				},
			},
			fbCfgEntityDecoration,
		},
		Output: fbCfgOutput,
	}

	// Empty directory
	emptyDir, err := ioutil.TempDir("", "test-load-empty")
	defer os.RemoveAll(emptyDir)
	require.NoError(t, err)

	// Directory containing one empty file with yml extension
	onlyEmptyCfg, err := ioutil.TempDir("", "test-load-non-empty")
	defer os.RemoveAll(onlyEmptyCfg)
	require.NoError(t, err)
	addFile(t, onlyEmptyCfg, "empty.yml", "")

	// Directory containing a single valid configuration file
	onlyValidCfg, err := ioutil.TempDir("", "test-load-content")
	defer os.RemoveAll(onlyValidCfg)
	require.NoError(t, err)
	addFile(t, onlyValidCfg, "valid.yml", validContent)

	// Directory containing only one example file
	onlyExampleFile, err := ioutil.TempDir("", "test-load-content")
	defer os.RemoveAll(onlyExampleFile)
	require.NoError(t, err)
	addFile(t, onlyExampleFile, "file.yml.example", validContent)

	// Directory containing one example file and one valid configuration file
	exampleFileAndValidCfg, err := ioutil.TempDir("", "test-load-content")
	defer os.RemoveAll(onlyExampleFile)
	require.NoError(t, err)
	addFile(t, exampleFileAndValidCfg, "file.yml.example", validContent)
	addFile(t, exampleFileAndValidCfg, "valid.yml", validContent)

	tests := []struct {
		name     string
		folder   string
		wantCfg  FBCfg
		expectOK bool
	}{
		{"empty folder", emptyDir, emptyCfg, false},
		{"non existing folder", "/some-non-existing-folder", emptyCfg, false},
		{"non empty folder with YML file but no configs", onlyEmptyCfg, emptyCfg, false},
		{"folder with valid file", onlyValidCfg, expectedCfg, true},
		{"folder with only example (non-yml) files", onlyExampleFile, emptyCfg, false},
		{"folder with a valid file and example (non-yml) files", exampleFileAndValidCfg, expectedCfg, true},
		{"folder with valid file (verbose enabled)", onlyValidCfg, expectedCfg, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// SUT
			conf := newTestConf(tt.folder, disabledTroubleshootCfg, false)
			cfg, ok := NewFolderLoader(conf, idnProvide, hostnameProvider).LoadAll()

			assert.Equal(t, tt.expectOK, ok)
			assert.Equal(t, tt.wantCfg, cfg)
		})
	}
}

func TestCfgLoader_LoadAll_VerboseEnabled(t *testing.T) {
	validContent := `
logs:
  - name: foo
    file: /file/path
`

	validFileFolder, err := ioutil.TempDir("", "test-load-content")
	defer os.RemoveAll(validFileFolder)
	require.NoError(t, err)
	addFile(t, validFileFolder, "file.yml", validContent)

	expectedCfg := FBCfg{
		Inputs: []FBCfgInput{
			{
				Name:           "tail",
				Tag:            "foo",
				Path:           "/file/path",
				BufferMaxSize:  "128k",
				MemBufferLimit: "16384k",
				DB:             dbDbPath,
				SkipLongLines:  "On",
				PathKey:        "filePath",
			},
		},
		Filters: []FBCfgFilter{
			{
				Name:  "record_modifier",
				Match: "foo",
				Records: map[string]string{
					"fb.input": "tail",
				},
			},
			fbCfgEntityDecoration,
		},
		Output: FBCfgOutput{
			Name:        "newrelic",
			Match:       "*",
			LicenseKey:  "license",
			SendMetrics: true,
		},
	}

	conf := newTestConf(validFileFolder, disabledTroubleshootCfg, true)
	cfg, ok := NewFolderLoader(conf, idnProvide, hostnameProvider).LoadAll()
	assert.Equal(t, true, ok)
	assert.Equal(t, expectedCfg, cfg)
}

func TestCfgLoader_LoadAll_TroubleshootDisabed(t *testing.T) {
	disabledTroubleshootCfg := config.NewTroubleshootCfg(false, false, "")
	_, ok := NewFolderLoader(newTestConf("", disabledTroubleshootCfg, false), idnProvide, hostnameProvider).LoadAll()
	assert.False(t, ok, "should return ok=false when there is no logging configuration directory and troubleshoot is disabled")
}

func TestCfgLoader_LoadAll_TroubleshootNoLogFile(t *testing.T) {
	troublesCfg := config.NewTroubleshootCfg(true, false, "")
	cfg, ok := NewFolderLoader(newTestConf("", troublesCfg, false), idnProvide, hostnameProvider).LoadAll()
	assert.Equal(t, ok, true, "Enabling troubleshoot with no logging configurations should start the log forwarder")
	assert.Equal(t, FBCfg{
		Inputs: []FBCfgInput{
			{
				Name:           "systemd",
				Tag:            fluentBitTagTroubleshoot,
				DB:             dbDbPath,
				Systemd_Filter: "_SYSTEMD_UNIT=newrelic-infra.service",
			},
		},
		Filters: []FBCfgFilter{
			{
				Name:  "record_modifier",
				Match: fluentBitTagTroubleshoot,
				Records: map[string]string{
					"fb.input": "systemd",
				},
			},
			fbCfgEntityDecoration,
		},
		Output: fbCfgOutput,
	}, cfg)
}

func TestCfgLoader_LoadAll_TroubleshootLogFile(t *testing.T) {
	troublesCfg := config.NewTroubleshootCfg(true, true, "/agent_log_file")
	cfg, ok := NewFolderLoader(newTestConf("", troublesCfg, false), idnProvide, hostnameProvider).LoadAll()
	assert.Equal(t, ok, true, "Enabling troubleshoot with no logging configurations should start the log forwarder")
	assert.Equal(t, FBCfg{
		Inputs: []FBCfgInput{
			{
				Name:           "tail",
				DB:             dbDbPath,
				Path:           "/agent_log_file",
				BufferMaxSize:  "128k",
				MemBufferLimit: "16384k",
				SkipLongLines:  "On",
				PathKey:        "filePath",
				Tag:            fluentBitTagTroubleshoot,
			},
		},
		Filters: []FBCfgFilter{
			{
				Name:  "record_modifier",
				Match: fluentBitTagTroubleshoot,
				Records: map[string]string{
					"fb.input": "tail",
				},
			},
			fbCfgEntityDecoration,
		},
		Output: fbCfgOutput,
	}, cfg)
}

func TestCfgLoader_parseYAML(t *testing.T) {
	ymlWithFile := []byte(`
logs:
  - name: foo
    file: /file/path
`)
	structWithFile := LogsCfg{
		{
			Name: "foo",
			File: "/file/path",
		},
	}

	ymlWithSystemd := []byte(`
logs:
  - name: bar
    systemd: bar-svc
    pattern: "regex"
`)
	structWithSystemd := LogsCfg{
		{
			Name:    "bar",
			Systemd: "bar-svc",
			Pattern: "regex",
		},
	}

	ymlInvalid := []byte(`
nooo:
  - name: fuuu
`)
	ymlPartiallyInvalid := []byte(`
logs:
  - name: fuuu
    wrong: field
`)
	ymlWithAttributes := []byte(`
logs:
  - name: attributed-file
    file: '/foo/bar.log'
    attributes:
      key1: value1
      key2: value2
      key3 with space: value3 with space
`)
	structWithAttributes := LogsCfg{
		{
			Name: "attributed-file",
			File: "/foo/bar.log",
			Attributes: map[string]string{
				"key1":            "value1",
				"key2":            "value2",
				"key3 with space": "value3 with space",
			},
		},
	}

	ymlWithTcpSyslog := []byte(`
logs:
  - name: syslog-tcp-test
    syslog:
      uri: tcp://0.0.0.0:5140
      parser: syslog-rfc5424
`)
	structWithTcpSyslog := LogsCfg{
		{
			Name: "syslog-tcp-test",
			Syslog: &LogSyslogCfg{
				URI:    "tcp://0.0.0.0:5140",
				Parser: "syslog-rfc5424",
			},
		},
	}

	ymlWithUdpSyslog := []byte(`
logs:
  - name: syslog-udp-test
    syslog:
      uri: udp://0.0.0.0:5140
      parser: syslog-rfc5424
`)
	structWithUdpSyslog := LogsCfg{
		{
			Name: "syslog-udp-test",
			Syslog: &LogSyslogCfg{
				URI:    "udp://0.0.0.0:5140",
				Parser: "syslog-rfc5424",
			},
		},
	}

	ymlWithUnixTcpSyslog := []byte(`
logs:
  - name: syslog-unix-tcp-test
    syslog:
      uri: unix_tcp:///var/tcp-socket-test
      parser: syslog-rfc3164
      unix_permissions: 0644
`)
	structWithUnixTcpSyslog := LogsCfg{
		{
			Name: "syslog-unix-tcp-test",
			Syslog: &LogSyslogCfg{
				URI:             "unix_tcp:///var/tcp-socket-test",
				Parser:          "syslog-rfc3164",
				UnixPermissions: "0644",
			},
		},
	}

	ymlWithUnixUdpSyslog := []byte(`
logs:
  - name: syslog-unix-udp-test
    syslog:
      uri: unix_udp:///var/udp-socket-test
      parser: syslog-rfc3164
      unix_permissions: 0644
    max_line_kb: 64
`)
	structWithUnixUdpSyslog := LogsCfg{
		{
			Name: "syslog-unix-udp-test",
			Syslog: &LogSyslogCfg{
				URI:             "unix_udp:///var/udp-socket-test",
				Parser:          "syslog-rfc3164",
				UnixPermissions: "0644",
			},
			MaxLineKb: 64,
		},
	}

	ymlWithTcp := []byte(`
logs:
  - name: tcp-test
    tcp:
      uri: tcp://0.0.0.0:1234
      format: none
      separator: \n
`)
	structWithTcp := LogsCfg{
		{
			Name: "tcp-test",
			Tcp: &LogTcpCfg{
				Uri:       "tcp://0.0.0.0:1234",
				Format:    "none",
				Separator: "\\n",
			},
		},
	}

	ymlWithExternalFBCfg := []byte(`
logs:
  - name: fb-test
    fluentbit:
      config_file: /path/to/fb/config
      parsers_file: /path/to/fb/parsers
`)
	structWithExternalFBCfg := LogsCfg{
		{
			Name: "fb-test",
			Fluentbit: &LogExternalFBCfg{
				CfgPath:     "/path/to/fb/config",
				ParsersPath: "/path/to/fb/parsers",
			},
		},
	}

	tests := []struct {
		name     string
		contents []byte
		wantC    LogsCfg
		wantErr  error
	}{
		{"empty file", []byte{}, nil, nil},
		{"input with file", ymlWithFile, structWithFile, nil},
		{"input with systemd and grep", ymlWithSystemd, structWithSystemd, nil},
		{"input invalid", ymlInvalid, nil, nil},
		{"input partially invalid", ymlPartiallyInvalid, nil, nil},
		{"file with attributes", ymlWithAttributes, structWithAttributes, nil},
		{"syslog tcp", ymlWithTcpSyslog, structWithTcpSyslog, nil},
		{"syslog udp", ymlWithUdpSyslog, structWithUdpSyslog, nil},
		{"syslog tcp_unix", ymlWithUnixTcpSyslog, structWithUnixTcpSyslog, nil},
		{"syslog udp_unix", ymlWithUnixUdpSyslog, structWithUnixUdpSyslog, nil},
		{"input tcp", ymlWithTcp, structWithTcp, nil},
		{"external FB config and parsers", ymlWithExternalFBCfg, structWithExternalFBCfg, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// SUT
			gotC, err := NewFolderLoader(newTestConf("", disabledTroubleshootCfg, false), idnProvide, hostnameProvider).parseYAML(tt.contents)
			assert.Equal(t, tt.wantErr, err)
			assert.Equal(t, tt.wantC, gotC)
		})
	}
}
func newTestConf(folder string, troubleCfg config.Troubleshoot, fluentBitVerbose bool) config.LogForward {
	cfg := &config.Config{
		LoggingHomeDir:    "/var/db/newrelic-infra/newrelic-integrations/logging",
		LoggingConfigsDir: folder,
		License:           "license",
	}
	if fluentBitVerbose {
		cfg.Log.Level = config.LogLevelTrace
		cfg.Log.IncludeFilters = map[string][]interface{}{"traces": {"supervisor"}}
	}
	return config.NewLogForward(cfg, troubleCfg)
}

type mockHostnameResolver struct {
}

func (m *mockHostnameResolver) Query() (full, short string, err error) {
	return "full", "ubuntu", nil
}

func (m *mockHostnameResolver) Long() string {
	return "full"
}

func addFile(t *testing.T, dir, name, contents string) {
	filePath := filepath.Join(dir, name)
	require.NoError(t, ioutil.WriteFile(filePath, []byte(contents), 0666))
}

const (
	nativeTail = "pipeline:\n  inputs:\n    - name: tail\n      path: /tmp/a.log\n"
	nativeSvc  = "service:\n  flush: 1\n"
	legacyLogs = "logs:\n  - name: x\n    file: /tmp/x.log\n"
)

func TestClassifyYAML(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		content string
		want    fileKind
		wantErr bool
	}{
		{name: "legacy", content: legacyLogs, want: kindLegacy},
		{name: "native pipeline", content: nativeTail, want: kindNative},
		{name: "native service only", content: nativeSvc, want: kindNative},
		{name: "native includes only", content: "includes:\n  - other.yaml\n", want: kindNative},
		{name: "empty", content: "", want: kindOther},
		{name: "comments only", content: "# nothing here\n", want: kindOther},
		{name: "unknown keys", content: "foo: bar\n", want: kindOther},
		{name: "legacy and native in one file", content: legacyLogs + nativeTail, wantErr: true},
		{name: "invalid yaml", content: "pipeline: [unclosed\n", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := classifyYAML([]byte(tc.content))
			if tc.wantErr {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestScanConfigFiles_GroupsByContentNotExtension(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	addFile(t, dir, "b-native.yml", nativeSvc)
	addFile(t, dir, "a-native.yaml", nativeTail)
	addFile(t, dir, "c-legacy.yml", legacyLogs)
	addFile(t, dir, "d-legacy.yaml", legacyLogs)
	addFile(t, dir, "empty.yml", "")
	addFile(t, dir, "notes.txt", nativeTail)
	addFile(t, dir, "example.yaml.example", nativeTail)
	addFile(t, dir, "typo.yaml", "pipline:\n  inputs: []\n")
	addFile(t, dir, "typo.ymal", nativeTail)

	files, err := NewFolderLoader(newTestConf(dir, disabledTroubleshootCfg, false), idnProvide, hostnameProvider).
		ScanConfigFiles()
	require.NoError(t, err)

	assert.Equal(t, []string{filepath.Join(dir, "a-native.yaml"), filepath.Join(dir, "b-native.yml")}, files.Native)
	assert.Equal(t, []string{filepath.Join(dir, "c-legacy.yml"), filepath.Join(dir, "d-legacy.yaml")}, files.Legacy)
	// Reported so the agent can warn: unknown top level key, or an extension that is not yml/yaml. Empty files and
	// *.example files are not.
	assert.Equal(t, []string{
		filepath.Join(dir, "notes.txt"), filepath.Join(dir, "typo.yaml"), filepath.Join(dir, "typo.ymal"),
	}, files.Ignored)
}

func TestBuildNative(t *testing.T) {
	t.Parallel()

	t.Run("includes every native file and adds the output", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		addFile(t, dir, "two.yml", nativeSvc)
		addFile(t, dir, "one.yaml", nativeTail)

		content, includes, err := NewFolderLoader(newTestConf(dir, disabledTroubleshootCfg, false), idnProvide, hostnameProvider).
			BuildNative()
		require.NoError(t, err)

		assert.Equal(t, []string{filepath.Join(dir, "one.yaml"), filepath.Join(dir, "two.yml")}, includes)
		assert.Contains(t, string(content), "- "+filepath.Join(dir, "one.yaml"))
		assert.Contains(t, string(content), "- "+filepath.Join(dir, "two.yml"))
		assert.Contains(t, string(content), "name: newrelic")
		assert.Contains(t, string(content), "licensekey: ${NR_LICENSE_KEY_ENV_VAR}")
		assert.NotContains(t, string(content), "license\n", "the key itself must never be written")
	})

	t.Run("legacy config next to native fails", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		addFile(t, dir, "native.yaml", nativeTail)
		addFile(t, dir, "logging.yml", legacyLogs)

		_, _, err := NewFolderLoader(newTestConf(dir, disabledTroubleshootCfg, false), idnProvide, hostnameProvider).
			BuildNative()
		require.ErrorIs(t, err, ErrLegacyWithNative)
		assert.Contains(t, err.Error(), filepath.Join(dir, "logging.yml"))
	})

	t.Run("no native file fails", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		addFile(t, dir, "empty.yml", "")

		_, _, err := NewFolderLoader(newTestConf(dir, disabledTroubleshootCfg, false), idnProvide, hostnameProvider).
			BuildNative()
		require.ErrorIs(t, err, ErrNoNativeFiles)
	})
}

func TestResolveFormat(t *testing.T) {
	t.Parallel()

	supported := func() error { return nil }
	unsupported := func() error { return errors.New("too old") }

	cases := []struct {
		name      string
		format    string
		supported func() error
		want      string
		wantErr   bool
	}{
		{name: "unset is legacy", format: "", supported: supported, want: FormatLegacy},
		{name: "legacy", format: "legacy", supported: supported, want: FormatLegacy},
		{name: "native", format: "native", supported: supported, want: FormatNative},
		{name: "native is case and space insensitive", format: " Native ", supported: supported, want: FormatNative},
		{name: "native but fluent bit too old", format: "native", supported: unsupported, wantErr: true},
		{name: "unknown value", format: "yaml", supported: supported, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			conf := newTestConf(t.TempDir(), disabledTroubleshootCfg, false)
			conf.ConfigFormat = tc.format

			got, err := NewFolderLoader(conf, idnProvide, hostnameProvider).ResolveFormat(tc.supported)
			if tc.wantErr {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLoadAll_LegacyModeIgnoresNativeFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	addFile(t, dir, "native.yaml", nativeTail)
	addFile(t, dir, "native-too.yml", nativeSvc)
	addFile(t, dir, "legacy.yml", legacyLogs)

	cfg, ok := NewFolderLoader(newTestConf(dir, disabledTroubleshootCfg, false), idnProvide, hostnameProvider).LoadAll()
	require.True(t, ok)
	require.Len(t, cfg.Inputs, 1, "only the legacy file produces an input")
	assert.Equal(t, "/tmp/x.log", cfg.Inputs[0].Path)

	_, statErr := os.Stat(filepath.Join(dir, "native.yaml"))
	require.NoError(t, statErr, "native files are left untouched")
}

func TestRootNativeFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	addFile(t, dir, "main.yaml", "includes:\n  - extra.yml\n  - parts/*.yaml\npipeline:\n  inputs: []\n")
	addFile(t, dir, "extra.yml", nativeTail)
	addFile(t, dir, "standalone.yaml", nativeTail)
	require.NoError(t, os.Mkdir(filepath.Join(dir, "parts"), 0o755))
	addFile(t, filepath.Join(dir, "parts"), "p1.yaml", nativeTail)

	all := []string{
		filepath.Join(dir, "extra.yml"),
		filepath.Join(dir, "main.yaml"),
		filepath.Join(dir, "standalone.yaml"),
		filepath.Join(dir, "parts", "p1.yaml"),
	}

	roots, included := rootNativeFiles(all)

	assert.Equal(t, []string{filepath.Join(dir, "main.yaml"), filepath.Join(dir, "standalone.yaml")}, roots)
	assert.ElementsMatch(t, []string{filepath.Join(dir, "extra.yml"), filepath.Join(dir, "parts", "p1.yaml")}, included)
}

func TestRootNativeFiles_Cycle(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	addFile(t, dir, "a.yaml", "includes:\n  - b.yaml\n")
	addFile(t, dir, "b.yaml", "includes:\n  - a.yaml\n")

	all := []string{filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")}
	roots, included := rootNativeFiles(all)

	assert.Equal(t, all, roots, "a cycle is left for Fluent Bit to report")
	assert.Empty(t, included)
}
