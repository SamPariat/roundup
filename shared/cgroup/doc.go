// Package cgroup exports the container's memory usage, working set and limit
// to Prometheus, read from the cgroup filesystem at scrape time. Metrics are
// named cgroup_* so they never clash with cAdvisor's container_* series. The
// limit comes from wherever the service runs (Cloud Run or any host that sets
// one), so the dashboard can plot process RSS against it without a cap being
// written into docker-compose; where nothing sets a limit, the limit metric
// is absent.
package cgroup
