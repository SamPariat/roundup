package cgroup

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
)

// defaultRoot is where a container sees its own cgroup mounted.
const defaultRoot = "/sys/fs/cgroup"

// v1UnlimitedFloor marks a cgroup v1 limit as unlimited. v1 has no "max"
// keyword: an unset limit reads as the largest page-rounded int64 (e.g.
// 9223372036854771712), and no real container is given anywhere near 4 EiB.
const v1UnlimitedFloor = uint64(1) << 62

// unlimitedV2 is what cgroup v2 writes in memory.max when no limit is set.
const unlimitedV2 = "max"

// statFields is the number of fields on a memory.stat line: key and value.
const statFields = 2

// layout names one cgroup version's memory files, relative to the root.
type layout struct {
	dir         string
	usage       string
	limit       string
	stat        string
	inactiveKey string
}

// v2Layout is cgroup v2's unified hierarchy: memory files sit in the root.
var v2Layout = layout{
	dir:         "",
	usage:       "memory.current",
	limit:       "memory.max",
	stat:        "memory.stat",
	inactiveKey: "inactive_file",
}

// v1Layout is cgroup v1's memory controller, kept in a memory/ subdirectory
// under different names. total_inactive_file includes child cgroups, matching
// usage_in_bytes, which does too.
var v1Layout = layout{
	dir:         "memory",
	usage:       "memory.usage_in_bytes",
	limit:       "memory.limit_in_bytes",
	stat:        "memory.stat",
	inactiveKey: "total_inactive_file",
}

// Metrics registers a collector on Prometheus' default registry that reports
// the container's memory usage and limit on every scrape. There is no service
// label: Prometheus adds the scrape job's name to every series.
//
// Call it once from main.go: a second registration of the same metrics on the
// default registry panics.
func Metrics() {
	prometheus.MustRegister(newMemoryCollector(defaultRoot))
}

// memoryCollector reads the cgroup's memory files at scrape time, so the
// numbers are always current and no goroutine polls the filesystem.
type memoryCollector struct {
	root string

	usageBytes      *prometheus.Desc
	workingSetBytes *prometheus.Desc
	limitBytes      *prometheus.Desc
}

// newMemoryCollector builds the collector Metrics registers; tests point it at
// a fake cgroup directory and register it on their own registry.
func newMemoryCollector(root string) *memoryCollector {
	return &memoryCollector{
		root: root,
		usageBytes: prometheus.NewDesc("cgroup_memory_usage_bytes",
			"Memory the container's cgroup is using, page cache included.", nil, nil),
		workingSetBytes: prometheus.NewDesc("cgroup_memory_working_set_bytes",
			"Memory the container's cgroup is using minus reclaimable inactive page cache: "+
				"what the OOM killer weighs.", nil, nil),
		limitBytes: prometheus.NewDesc("cgroup_memory_limit_bytes",
			"Memory limit of the container's cgroup; absent when unlimited.", nil, nil),
	}
}

// Describe sends the descriptor of every metric the collector reports.
func (c *memoryCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{c.usageBytes, c.workingSetBytes, c.limitBytes} {
		ch <- desc
	}
}

// Collect reports each value it can read and skips the rest: a missing or
// garbled file means the host does not expose that figure, which is not worth
// failing the whole scrape over.
func (c *memoryCollector) Collect(ch chan<- prometheus.Metric) {
	l := v2Layout
	usage, usageOK := readUint(c.path(l, l.usage))

	// Without cgroup v2's memory.current the host is on cgroup v1.
	if !usageOK {
		l = v1Layout
		usage, usageOK = readUint(c.path(l, l.usage))
	}

	gauge := func(desc *prometheus.Desc, v uint64) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(v))
	}

	if usageOK {
		gauge(c.usageBytes, usage)

		// Working set is usage minus inactive file cache, the kubelet and
		// cAdvisor definition: the kernel reclaims that cache before it
		// OOM-kills, so raw usage overstates how close the container is.
		if inactive, ok := readStatKey(c.path(l, l.stat), l.inactiveKey); ok {
			gauge(c.workingSetBytes, usage-min(inactive, usage))
		}
	}

	if limit, ok := readLimit(c.path(l, l.limit)); ok {
		gauge(c.limitBytes, limit)
	}
}

// path joins the collector's root, the layout's directory and a file name.
func (c *memoryCollector) path(l layout, file string) string {
	return filepath.Join(c.root, l.dir, file)
}

// readUint reads a file holding one unsigned integer, as cgroup files do.
// ok is false when the file is unreadable or does not hold a number.
func readUint(path string) (uint64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}

	return parseUint(string(raw))
}

// readLimit reads a memory limit file; ok is false when the file is
// unreadable, garbled or says the cgroup is unlimited.
func readLimit(path string) (uint64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}

	return parseLimit(string(raw))
}

// readStatKey reads one value from a memory.stat file, whose lines are
// "key value" pairs. ok is false when the file is unreadable, the key is
// missing or its value is not a number.
func readStatKey(path, key string) (uint64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}

	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) == statFields && fields[0] == key {
			return parseUint(fields[1])
		}
	}

	return 0, false
}

// parseUint parses a cgroup file's contents, ignoring the trailing newline.
func parseUint(s string) (uint64, bool) {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, false
	}

	return v, true
}

// parseLimit parses a memory limit in either cgroup version. ok is false for
// v2's "max", for v1's near-int64 unlimited sentinel and for garbage, so an
// unlimited container reports no limit rather than a meaningless huge one.
func parseLimit(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	if s == unlimitedV2 {
		return 0, false
	}

	v, ok := parseUint(s)
	if !ok || v >= v1UnlimitedFloor {
		return 0, false
	}

	return v, true
}
