package cgroup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	usageName = "cgroup_memory_usage_bytes"
	limitName = "cgroup_memory_limit_bytes"

	workingSetName = "cgroup_memory_working_set_bytes"

	v1Unlimited = "9223372036854771712"
	filePerm    = 0o600
	dirPerm     = 0o750

	v1NearUnlimited = "4611686018427383808" // (1<<62)-4096, a real if huge limit
)

// writeFiles creates the given files, keyed by path relative to root.
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()

	for name, content := range files {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), dirPerm))
		require.NoError(t, os.WriteFile(path, []byte(content), filePerm))
	}
}

func TestMemoryCollector(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  map[string]float64
	}{
		{
			name: "v2 with a limit and working set",
			files: map[string]string{
				"memory.current": "1048576", "memory.max": "2097152",
				"memory.stat": "anon 1\ninactive_file 262144\nactive_file 5\n",
			},
			want: map[string]float64{usageName: 1048576, limitName: 2097152, workingSetName: 786432},
		},
		{
			name:  "v2 unlimited omits the limit",
			files: map[string]string{"memory.current": "1048576", "memory.max": "max"},
			want:  map[string]float64{usageName: 1048576},
		},
		{
			name: "v1 with a limit and working set",
			files: map[string]string{
				"memory/memory.usage_in_bytes": "4096", "memory/memory.limit_in_bytes": "8192",
				"memory/memory.stat": "cache 1\ntotal_inactive_file 1024\n",
			},
			want: map[string]float64{usageName: 4096, limitName: 8192, workingSetName: 3072},
		},
		{
			name:  "v1 sentinel omits the limit",
			files: map[string]string{"memory/memory.usage_in_bytes": "4096", "memory/memory.limit_in_bytes": v1Unlimited},
			want:  map[string]float64{usageName: 4096},
		},
		{
			name:  "v1 limit just below the sentinel is reported",
			files: map[string]string{"memory/memory.usage_in_bytes": "4096", "memory/memory.limit_in_bytes": v1NearUnlimited},
			want:  map[string]float64{usageName: 4096, limitName: 4611686018427383808},
		},
		{
			name:  "no files exports nothing",
			files: map[string]string{},
			want:  map[string]float64{},
		},
		{
			name:  "garbage omits the metric",
			files: map[string]string{"memory.current": "1048576", "memory.max": "lots"},
			want:  map[string]float64{usageName: 1048576},
		},
		{
			name: "trailing newline is accepted",
			files: map[string]string{
				"memory.current": "1048576\n", "memory.max": "2097152\n", "memory.stat": "inactive_file 1024\n",
			},
			want: map[string]float64{usageName: 1048576, limitName: 2097152, workingSetName: 1047552},
		},
		{
			name:  "working set clamps to zero",
			files: map[string]string{"memory.current": "1000", "memory.stat": "inactive_file 5000\n"},
			want:  map[string]float64{usageName: 1000, workingSetName: 0},
		},
		{
			name:  "working set omitted without memory.stat",
			files: map[string]string{"memory.current": "1000", "memory.max": "2000"},
			want:  map[string]float64{usageName: 1000, limitName: 2000},
		},
		{
			name:  "working set omitted when the key is missing",
			files: map[string]string{"memory.current": "1000", "memory.stat": "anon 1\n"},
			want:  map[string]float64{usageName: 1000},
		},
		{
			name: "v2 wins when both versions are present",
			files: map[string]string{
				"memory.current": "100", "memory.max": "200",
				"memory/memory.usage_in_bytes": "999", "memory/memory.limit_in_bytes": "9999",
			},
			want: map[string]float64{usageName: 100, limitName: 200},
		},
		{
			name:  "v1 limit alone is reported without usage",
			files: map[string]string{"memory/memory.limit_in_bytes": "8192"},
			want:  map[string]float64{limitName: 8192},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFiles(t, root, tt.files)

			collector := newMemoryCollector(root)
			reg := prometheus.NewRegistry()
			require.NoError(t, reg.Register(collector))

			assert.Equal(t, len(tt.want), testutil.CollectAndCount(collector))

			families, err := reg.Gather()
			require.NoError(t, err)

			got := make(map[string]float64, len(families))
			for _, f := range families {
				got[f.GetName()] = f.GetMetric()[0].GetGauge().GetValue()
			}

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMemoryCollectorLint(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"memory.current": "1048576", "memory.max": "2097152", "memory.stat": "inactive_file 1024\n",
	})

	problems, err := testutil.CollectAndLint(newMemoryCollector(root))
	require.NoError(t, err)
	assert.Empty(t, problems)
}
