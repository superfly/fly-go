package fly

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestIsReleaseCommandMachine(t *testing.T) {
	type testcase struct {
		name     string
		machine  Machine
		expected bool
	}

	cases := []testcase{
		{
			name:     "release machine using 'process_group'",
			expected: true,
			machine: Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{
						"process_group": "release_command",
					},
				},
			},
		},
		{
			name:     "release machine using 'fly_process_group'",
			expected: true,
			machine: Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{
						"fly_process_group": "fly_app_release_command",
					},
				},
			},
		},
		{
			name:     "non-release machine using 'fly_process_group'",
			expected: false,
			machine: Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{
						"fly_process_group": "web",
					},
				},
			},
		},
		{
			name:     "non-release machine using 'process_group'",
			expected: false,
			machine: Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{
						"process_group": "web",
					},
				},
			},
		},
	}

	for _, tc := range cases {
		result := tc.machine.IsReleaseCommandMachine()
		if result != tc.expected {
			t.Errorf("%s, got '%v', want '%v'", tc.name, result, tc.expected)
		}
	}
}

func TestGetProcessGroup(t *testing.T) {
	type testcase struct {
		name     string
		machine  *Machine
		expected string
	}

	cases := []testcase{
		{
			name:     "machine with only 'process_group'",
			expected: "web",
			machine: &Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{
						"process_group": "web",
					},
				},
			},
		},
		{
			name:     "machine with both 'process_group' & 'fly_process_group'",
			expected: "app",
			machine: &Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{
						"process_group":     "web",
						"fly_process_group": "app",
					},
				},
			},
		},
		{
			name:     "machine with only 'fly_process_group'",
			expected: "web",
			machine: &Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{
						"fly_process_group": "web",
					},
				},
			},
		},
		{
			name:     "machine with incomplete config and 'fly_process_group'",
			expected: "web",
			machine: &Machine{
				IncompleteConfig: &MachineConfig{
					Metadata: map[string]string{
						"fly_process_group": "web",
					},
				},
			},
		},
	}

	for _, tc := range cases {
		result := tc.machine.ProcessGroup()
		if result != tc.expected {
			t.Errorf("%s, got '%v', want '%v'", tc.name, result, tc.expected)
		}
	}
}

func TestMachineGuest_SetSize(t *testing.T) {
	var guest MachineGuest

	if err := guest.SetSize("unknown"); err == nil {
		t.Error("want error for invalid kind")
	}

	if err := guest.SetSize("shared-cpu-3x"); err == nil {
		t.Error("want error for invalid preset name")
	}

	// Set GPU related fields that must be unset for non-gpu-size-alias
	if err := guest.SetSize("a100-40gb"); err != nil {
		t.Errorf("got error for valid preset name: %v", err)
	} else {
		if guest.GPUs != 1 {
			t.Errorf("Expected 1 gpu, got: %v", guest.GPUs)
		}
		if guest.GPUKind != "a100-pcie-40gb" {
			t.Errorf("Expected a100-pcie-40gb gpu kind, got: %v", guest.GPUKind)
		}
	}

	if err := guest.SetSize("performance-4x"); err != nil {
		t.Errorf("got error for valid preset name: %v", err)
	} else {
		if guest.CPUs != 4 {
			t.Errorf("Expected 4 cpus, got: %v", guest.CPUs)
		}
		if guest.CPUKind != "performance" {
			t.Errorf("Expected performance cpu kind, got: %v", guest.CPUKind)
		}
		if guest.MemoryMB != 8192 {
			t.Errorf("Expected 8192 MB of memory , got: %v", guest.MemoryMB)
		}
		if guest.GPUs != 0 {
			t.Errorf("Expected 0 gpus, got: %v", guest.GPUs)
		}
		if guest.GPUKind != "" {
			t.Errorf("Expected non gpu kind, got: %v", guest.GPUKind)
		}
	}
}

func TestMachineGuest_ToSize(t *testing.T) {
	for want, guest := range MachinePresets {
		got := guest.ToSize()
		if want != got {
			t.Errorf("want '%s', got '%s'", want, got)
		}
	}

	got := (&MachineGuest{}).ToSize()
	if got != "unknown" {
		t.Errorf("want 'unknown', got '%s'", got)
	}
}

func TestMachineMostRecentStartTimeAfterLaunch(t *testing.T) {
	type testcase struct {
		name        string
		machine     *Machine
		expected    time.Time
		expectedErr bool
	}
	var (
		time01 = time.Now()
		time05 = time01.Add(5 * time.Second)
		time17 = time01.Add(17 * time.Second)
		time99 = time01.Add(99 * time.Second)
	)
	cases := []testcase{
		{name: "nil machine", machine: nil, expectedErr: true},
		{name: "no events", machine: &Machine{}, expectedErr: true},
		{
			name: "launch only event", expectedErr: true,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "launch", Timestamp: time01.UnixMilli()},
			}},
		},
		{
			name: "start only event", expectedErr: true,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "start", Timestamp: time01.UnixMilli()},
			}},
		},
		{
			name: "launch after start", expectedErr: true,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "launch", Timestamp: time05.UnixMilli()},
				{Type: "start", Timestamp: time01.UnixMilli()},
			}},
		},
		{
			name: "exit after start", expectedErr: true,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "exit", Timestamp: time05.UnixMilli()},
				{Type: "start", Timestamp: time01.UnixMilli()},
			}},
		},
		{
			name: "launch, start", expected: time17,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "start", Timestamp: time17.UnixMilli()},
				{Type: "launch", Timestamp: time05.UnixMilli()},
			}},
		},
		{
			name: "exit, launch, start", expected: time17,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "start", Timestamp: time17.UnixMilli()},
				{Type: "launch", Timestamp: time05.UnixMilli()},
				{Type: "exit", Timestamp: time01.UnixMilli()},
			}},
		},
		{
			name: "exit, launch, start, exit", expectedErr: true,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "exit", Timestamp: time99.UnixMilli()},
				{Type: "start", Timestamp: time17.UnixMilli()},
				{Type: "launch", Timestamp: time05.UnixMilli()},
				{Type: "exit", Timestamp: time01.UnixMilli()},
			}},
		},
		{
			name: "launch, start, exit, start", expected: time99,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "start", Timestamp: time99.UnixMilli()},
				{Type: "exit", Timestamp: time17.UnixMilli()},
				{Type: "start", Timestamp: time05.UnixMilli()},
				{Type: "launch", Timestamp: time01.UnixMilli()},
			}},
		},
		{
			name: "launch, exit, start, exit", expectedErr: true,
			machine: &Machine{Events: []*MachineEvent{
				{Type: "exit", Timestamp: time99.UnixMilli()},
				{Type: "start", Timestamp: time17.UnixMilli()},
				{Type: "exit", Timestamp: time05.UnixMilli()},
				{Type: "launch", Timestamp: time01.UnixMilli()},
			}},
		},
	}
	for _, testCase := range cases {
		actual, err := testCase.machine.MostRecentStartTimeAfterLaunch()
		if testCase.expectedErr {
			if err == nil {
				t.Error(testCase.name, "expected error, got nil")
			}
		} else {
			if err != nil {
				t.Error(testCase.name, "unexpected error:", err)
			} else {
				delta := testCase.expected.Sub(actual)
				if delta < -1*time.Millisecond || delta > 1*time.Millisecond {
					t.Error(testCase.name, "expected", testCase.expected, "got", actual)
				}
			}
		}
	}
}

func TestMachinePersistRootfsUnmarshalJSON(t *testing.T) {
	type testcase struct {
		input  string
		output MachinePersistRootfs
	}
	cases := []testcase{
		{`null`, MachinePersistRootfsNone},
		{`""`, MachinePersistRootfsNone},
		{`"none"`, MachinePersistRootfsNone},
		{`"never"`, MachinePersistRootfsNever},
		{`"restart"`, MachinePersistRootfsRestart},
		{`"always"`, MachinePersistRootfsAlways},
		{`0`, MachinePersistRootfsNone},
		{`1`, MachinePersistRootfsNever},
		{`2`, MachinePersistRootfsRestart},
		{`3`, MachinePersistRootfsAlways},
	}
	for _, testCase := range cases {
		var s MachinePersistRootfs
		if err := json.Unmarshal([]byte(testCase.input), &s); err != nil {
			t.Errorf("input %s: unexpected error: %v", testCase.input, err)
		} else if s != testCase.output {
			t.Errorf("input %s: expected %v, got %v", testCase.input, testCase.output, s)
		}
	}
}

func TestMachineRootfsJSON(t *testing.T) {
	t.Run("marshal", func(t *testing.T) {
		cases := []struct {
			name   string
			input  MachineConfig
			output string
		}{
			{
				name:   "rootfs with persist and size",
				input:  MachineConfig{Rootfs: &MachineRootfs{Persist: MachinePersistRootfsAlways, SizeGB: 10}},
				output: `{"init":{},"rootfs":{"persist":"always","size_gb":10}}`,
			},
			{
				name:   "rootfs with persist only",
				input:  MachineConfig{Rootfs: &MachineRootfs{Persist: MachinePersistRootfsRestart}},
				output: `{"init":{},"rootfs":{"persist":"restart"}}`,
			},
			{
				name:   "nil rootfs omitted",
				input:  MachineConfig{},
				output: `{"init":{}}`,
			},
		}
		for _, tc := range cases {
			b, err := json.Marshal(tc.input)
			if err != nil {
				t.Errorf("%s: unexpected error: %v", tc.name, err)
			} else if string(b) != tc.output {
				t.Errorf("%s: got %s, want %s", tc.name, string(b), tc.output)
			}
		}
	})

	t.Run("unmarshal", func(t *testing.T) {
		cases := []struct {
			name    string
			input   string
			persist MachinePersistRootfs
			sizeGB  uint64
		}{
			{"persist and size", `{"rootfs":{"persist":"always","size_gb":10}}`, MachinePersistRootfsAlways, 10},
			{"persist only", `{"rootfs":{"persist":"restart"}}`, MachinePersistRootfsRestart, 0},
			{"size only", `{"rootfs":{"size_gb":5}}`, MachinePersistRootfsNone, 5},
			{"no rootfs", `{}`, MachinePersistRootfsNone, 0},
		}
		for _, tc := range cases {
			var mc MachineConfig
			if err := json.Unmarshal([]byte(tc.input), &mc); err != nil {
				t.Errorf("%s: unexpected error: %v", tc.name, err)
				continue
			}
			if tc.persist == MachinePersistRootfsNone && tc.sizeGB == 0 {
				if mc.Rootfs != nil {
					t.Errorf("%s: expected nil rootfs, got %+v", tc.name, mc.Rootfs)
				}

				continue
			}
			if mc.Rootfs == nil {
				t.Errorf("%s: expected non-nil rootfs", tc.name)
				continue
			}
			if mc.Rootfs.Persist != tc.persist {
				t.Errorf("%s: persist got %v, want %v", tc.name, mc.Rootfs.Persist, tc.persist)
			}
			if mc.Rootfs.SizeGB != tc.sizeGB {
				t.Errorf("%s: size_gb got %d, want %d", tc.name, mc.Rootfs.SizeGB, tc.sizeGB)
			}
		}
	})
}

func TestMachineCacheDriveJSON(t *testing.T) {
	t.Run("marshal", func(t *testing.T) {
		cases := []struct {
			name   string
			input  MachineConfig
			output string
		}{
			{
				name:   "cache drive with size",
				input:  MachineConfig{CacheDrive: &MachineCacheDrive{SizeMB: 1024}},
				output: `{"init":{},"cache_disk":{"size_mb":1024}}`,
			},
			{
				name:   "nil cache drive omitted",
				input:  MachineConfig{},
				output: `{"init":{}}`,
			},
		}
		for _, tc := range cases {
			b, err := json.Marshal(tc.input)
			if err != nil {
				t.Errorf("%s: unexpected error: %v", tc.name, err)
			} else if string(b) != tc.output {
				t.Errorf("%s: got %s, want %s", tc.name, string(b), tc.output)
			}
		}
	})

	t.Run("unmarshal", func(t *testing.T) {
		cases := []struct {
			name   string
			input  string
			sizeMB uint64
		}{
			{"with size", `{"cache_drive":{"size_mb":2048}}`, 2048},
			{"no cache drive", `{}`, 0},
		}
		for _, tc := range cases {
			var mc MachineConfig
			if err := json.Unmarshal([]byte(tc.input), &mc); err != nil {
				t.Errorf("%s: unexpected error: %v", tc.name, err)
				continue
			}
			if tc.sizeMB == 0 {
				if mc.CacheDrive != nil {
					t.Errorf("%s: expected nil cache_drive, got %+v", tc.name, mc.CacheDrive)
				}

				continue
			}
			if mc.CacheDrive == nil {
				t.Errorf("%s: expected non-nil cache_drive", tc.name)
				continue
			}
			if mc.CacheDrive.SizeMB != tc.sizeMB {
				t.Errorf("%s: size_mb got %d, want %d", tc.name, mc.CacheDrive.SizeMB, tc.sizeMB)
			}
		}
	})
}

func TestMachineAutostopUnmarshalJSON(t *testing.T) {
	type testcase struct {
		input  string
		output MachineAutostop
	}
	cases := []testcase{
		{`false`, MachineAutostopOff},
		{`true`, MachineAutostopStop},
		{`"off"`, MachineAutostopOff},
		{`"stop"`, MachineAutostopStop},
		{`"suspend"`, MachineAutostopSuspend},
	}
	for _, testCase := range cases {
		var s MachineAutostop
		if err := json.Unmarshal([]byte(testCase.input), &s); err != nil {
			t.Errorf("input %s: unexpected error: %v", testCase.input, err)
		} else if s != testCase.output {
			t.Errorf("input %s: expected %v, got %v", testCase.input, testCase.output, s)
		}
	}
}

func TestMachineAutostopMarshalJSON(t *testing.T) {
	type testcase struct {
		input  MachineAutostop
		output string
	}
	cases := []testcase{
		{MachineAutostopOff, `false`}, // it's important for backward-compatibility
		{MachineAutostopStop, `true`}, // that these are serialized as booleans!
		{MachineAutostopSuspend, `"suspend"`},
	}
	for _, testCase := range cases {
		b, err := json.Marshal(testCase.input)
		if err != nil {
			t.Errorf("input %v: unexpected error: %v", testCase.input, err)
		} else if !bytes.Equal(b, []byte(testCase.output)) {
			t.Errorf("input %v: expected %v, got %s", testCase.input, testCase.output, string(b))
		}
	}
}

func TestIsAppV2(t *testing.T) {
	type testcase struct {
		name     string
		machine  *Machine
		expected bool
	}

	cases := []testcase{
		{
			name:     "machine with 'fly_platform_version=v2'",
			expected: true,
			machine: &Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{"fly_platform_version": "v2"},
				},
			},
		},
		{
			name:     "machine with non v2 'fly_platform_version'",
			expected: false,
			machine: &Machine{
				Config: &MachineConfig{
					Metadata: map[string]string{"fly_platform_version": "v1"},
				},
			},
		},
		{
			name:     "machine without config",
			expected: false,
			machine:  &Machine{},
		},
		{
			name:     "machine with 'fly_platform_version=v2' in incomplete config",
			expected: true,
			machine: &Machine{
				IncompleteConfig: &MachineConfig{
					Metadata: map[string]string{"fly_platform_version": "v2"},
				},
			},
		},
	}

	for _, tc := range cases {
		result := tc.machine.IsAppsV2()
		if result != tc.expected {
			t.Errorf("%s, got '%v', want '%v'", tc.name, result, tc.expected)
		}
	}
}

func TestReplayCacheMarshalJSON(t *testing.T) {
	type testcase struct {
		name   string
		input  HTTPOptions
		output string
	}

	cases := []testcase{
		{
			name: "single cookie-based replay cache",
			input: HTTPOptions{
				ReplayCache: []ReplayCache{
					{
						PathPrefix:  "/",
						TTLSeconds:  300,
						Type:        "cookie",
						Name:        "session_id",
						AllowBypass: false,
					},
				},
			},
			output: `{"replay_cache":[{"path_prefix":"/","ttl_seconds":300,"type":"cookie","name":"session_id"}]}`,
		},
		{
			name: "multiple replay cache entries",
			input: HTTPOptions{
				ReplayCache: []ReplayCache{
					{
						PathPrefix:  "/",
						TTLSeconds:  300,
						Type:        "cookie",
						Name:        "session_id",
						AllowBypass: false,
					},
					{
						PathPrefix:  "/api",
						TTLSeconds:  600,
						Type:        "header",
						Name:        "Authorization",
						AllowBypass: true,
					},
				},
			},
			output: `{"replay_cache":[{"path_prefix":"/","ttl_seconds":300,"type":"cookie","name":"session_id"},{"path_prefix":"/api","ttl_seconds":600,"type":"header","name":"Authorization","allow_bypass":true}]}`,
		},
		{
			name: "header-based with allow_bypass",
			input: HTTPOptions{
				ReplayCache: []ReplayCache{
					{
						PathPrefix:  "/admin",
						TTLSeconds:  180,
						Type:        "header",
						Name:        "X-Admin-Session",
						AllowBypass: true,
					},
				},
			},
			output: `{"replay_cache":[{"path_prefix":"/admin","ttl_seconds":180,"type":"header","name":"X-Admin-Session","allow_bypass":true}]}`,
		},
		{
			name:   "empty replay cache",
			input:  HTTPOptions{},
			output: `{}`,
		},
	}

	for _, testCase := range cases {
		b, err := json.Marshal(testCase.input)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", testCase.name, err)
		} else if !bytes.Equal(b, []byte(testCase.output)) {
			t.Errorf("%s, got '%s', want '%s'", testCase.name, string(b), testCase.output)
		}
	}
}

func TestReplayCacheUnmarshalJSON(t *testing.T) {
	type testcase struct {
		name   string
		input  string
		output HTTPOptions
	}

	cases := []testcase{
		{
			name:  "single cookie-based replay cache",
			input: `{"replay_cache":[{"path_prefix":"/","ttl_seconds":300,"type":"cookie","name":"session_id"}]}`,
			output: HTTPOptions{
				ReplayCache: []ReplayCache{
					{
						PathPrefix:  "/",
						TTLSeconds:  300,
						Type:        "cookie",
						Name:        "session_id",
						AllowBypass: false,
					},
				},
			},
		},
		{
			name:  "multiple replay cache entries",
			input: `{"replay_cache":[{"path_prefix":"/","ttl_seconds":300,"type":"cookie","name":"session_id","allow_bypass":false},{"path_prefix":"/api","ttl_seconds":600,"type":"header","name":"Authorization","allow_bypass":true}]}`,
			output: HTTPOptions{
				ReplayCache: []ReplayCache{
					{
						PathPrefix:  "/",
						TTLSeconds:  300,
						Type:        "cookie",
						Name:        "session_id",
						AllowBypass: false,
					},
					{
						PathPrefix:  "/api",
						TTLSeconds:  600,
						Type:        "header",
						Name:        "Authorization",
						AllowBypass: true,
					},
				},
			},
		},
		{
			name:   "empty http options",
			input:  `{}`,
			output: HTTPOptions{},
		},
	}

	for _, testCase := range cases {
		var result HTTPOptions
		if err := json.Unmarshal([]byte(testCase.input), &result); err != nil {
			t.Errorf("%s: unexpected error: %v", testCase.name, err)
		}

		if len(result.ReplayCache) != len(testCase.output.ReplayCache) {
			t.Errorf("%s, got '%d' replay cache entries, want '%d'", testCase.name, len(result.ReplayCache), len(testCase.output.ReplayCache))
			continue
		}

		for i, rc := range result.ReplayCache {
			want := testCase.output.ReplayCache[i]
			if rc.PathPrefix != want.PathPrefix || rc.TTLSeconds != want.TTLSeconds || rc.Type != want.Type || rc.Name != want.Name || rc.AllowBypass != want.AllowBypass {
				t.Errorf("%s entry %d, got %+v, want %+v", testCase.name, i, rc, want)
			}
		}
	}
}

func TestMachineCacheDrivePathJSONRoundTrip(t *testing.T) {
	for _, raw := range []string{
		`{"cache_drive":{"size_mb":10240,"path":"/cache"}}`,
		`{"cache_drive":{"size_mb":1024}}`,
	} {
		var config MachineConfig
		if err := json.Unmarshal([]byte(raw), &config); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		var roundtrip MachineConfig
		if err := json.Unmarshal(encoded, &roundtrip); err != nil {
			t.Fatal(err)
		}
		if config.CacheDrive == nil || roundtrip.CacheDrive == nil || *config.CacheDrive != *roundtrip.CacheDrive {
			t.Fatalf("cache declaration lost during JSON roundtrip: %s", encoded)
		}
	}
}

func TestMachineConfigCacheDiskAliases(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        *MachineCacheDrive
		invalid     bool
	}{
		{name: "new mounted", input: `{"cache_disk":{"size_mb":64,"path":"/cache"}}`, want: &MachineCacheDrive{SizeMB: 64, Path: "/cache"}},
		{name: "legacy mounted", input: `{"cache_drive":{"size_mb":64,"path":"/cache"}}`, want: &MachineCacheDrive{SizeMB: 64, Path: "/cache"}},
		{name: "legacy raw", input: `{"cache_drive":{"size_mb":1024}}`, want: &MachineCacheDrive{SizeMB: 1024}},
		{name: "matching aliases", input: `{"cache_disk":{"path":"/cache","size_mb":64},"cache_drive":{"size_mb":64,"path":"/cache"}}`, want: &MachineCacheDrive{SizeMB: 64, Path: "/cache"}},
		{name: "different sizes", input: `{"cache_disk":{"size_mb":64},"cache_drive":{"size_mb":128}}`, invalid: true},
		{name: "different paths", input: `{"cache_disk":{"size_mb":64,"path":"/cache"},"cache_drive":{"size_mb":64,"path":"/other"}}`, invalid: true},
		{name: "null disk conflict", input: `{"cache_disk":null,"cache_drive":{"size_mb":64}}`, invalid: true},
		{name: "null drive conflict", input: `{"cache_drive":null,"cache_disk":{"size_mb":64}}`, invalid: true},
		{name: "both null", input: `{"cache_drive":null,"cache_disk":null}`},
		{name: "disabled", input: `{"cache_disk":{"size_mb":0}}`, want: &MachineCacheDrive{}},
		{name: "absent", input: `{}`},
		{name: "invalid legacy type", input: `{"cache_drive":1}`, invalid: true},
		{name: "invalid new type", input: `{"cache_disk":1}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var config MachineConfig
			err := json.Unmarshal([]byte(tc.input), &config)
			if (err != nil) != tc.invalid {
				t.Fatalf("decode error = %v, want invalid %v", err, tc.invalid)
			}
			if tc.invalid {
				return
			}
			if (config.CacheDrive == nil) != (tc.want == nil) || (tc.want != nil && *config.CacheDrive != *tc.want) {
				t.Fatalf("cache = %+v, want %+v", config.CacheDrive, tc.want)
			}
			encoded, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if _, ok := fields["cache_drive"]; ok {
				t.Fatalf("legacy key emitted: %s", encoded)
			}
			if _, ok := fields["cache_disk"]; ok != (tc.want != nil) {
				t.Fatalf("canonical key presence incorrect: %s", encoded)
			}
			var roundtrip MachineConfig
			if err := json.Unmarshal(encoded, &roundtrip); err != nil {
				t.Fatal(err)
			}
			if (roundtrip.CacheDrive == nil) != (tc.want == nil) || (tc.want != nil && *roundtrip.CacheDrive != *tc.want) {
				t.Fatalf("roundtrip lost cache: %s", encoded)
			}
		})
	}
}

func TestMachineConfigJSONPreservesOtherFields(t *testing.T) {
	var machine Machine
	err := json.Unmarshal([]byte(`{"id":"abc","config":{"image":"alpine","env":{"HELLO":"world"},"mounts":[{"volume":"vol_abc","path":"/data"}],"cache_drive":{"size_mb":64,"path":"/cache"}}}`), &machine)
	if err != nil {
		t.Fatal(err)
	}
	if machine.ID != "abc" || machine.Config.Image != "alpine" || machine.Config.Env["HELLO"] != "world" || len(machine.Config.Mounts) != 1 || machine.Config.Mounts[0].Volume != "vol_abc" {
		t.Fatalf("unrelated fields lost: %+v", machine)
	}
	// Decoding a partial config into an existing value retains omitted fields,
	// while an explicit null clears the cache, just like standard JSON decoding.
	if err := json.Unmarshal([]byte(`{"cache_drive":null}`), machine.Config); err != nil {
		t.Fatal(err)
	}
	if machine.Config.CacheDrive != nil || machine.Config.Image != "alpine" {
		t.Fatalf("partial update lost fields: %+v", machine.Config)
	}
}

func TestMachineRootfsUsageUnmarshal(t *testing.T) {
	for _, tc := range []struct {
		name, input    string
		image, overlay *uint64
		invalid        bool
	}{
		{name: "API strings", input: `{"image_bytes":"217579520","overlay_bytes":"0"}`, image: rootfsBytes(217579520), overlay: rootfsBytes(0)},
		{name: "numbers", input: `{"image_bytes":1024,"overlay_bytes":512}`, image: rootfsBytes(1024), overlay: rootfsBytes(512)},
		{name: "absent", input: `{}`},
		{name: "partial", input: `{"image_bytes":"1024"}`, image: rootfsBytes(1024)},
		{name: "null", input: `{"image_bytes":null,"overlay_bytes":null}`},
		{name: "negative", input: `{"image_bytes":"-1"}`, invalid: true},
		{name: "overflow", input: `{"image_bytes":"18446744073709551616"}`, invalid: true},
		{name: "invalid", input: `{"image_bytes":"abc"}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req MachineRequest
			err := json.Unmarshal([]byte(`{"rootfs_usage":`+tc.input+`}`), &req)
			if tc.invalid {
				if err == nil {
					t.Fatal("expected invalid measurement to fail decoding")
				}

				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if req.RootfsUsage == nil {
				t.Fatal("missing rootfs usage")
			}
			for _, field := range []struct{ got, want *uint64 }{{req.RootfsUsage.ImageBytes, tc.image}, {req.RootfsUsage.OverlayBytes, tc.overlay}} {
				if (field.got == nil) != (field.want == nil) || (field.got != nil && *field.got != *field.want) {
					t.Fatalf("unexpected measurement: %+v", req.RootfsUsage)
				}
			}
		})
	}
}

func rootfsBytes(value uint64) *uint64 { return &value }
