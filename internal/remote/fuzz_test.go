package remote

import (
	"strings"
	"testing"
)

// FuzzRemoteSupervisors exercises all remote supervisor command builders and output
// parsers against arbitrary fuzz input, asserting strict shell-injection safety and
// panic-free parsing.
func FuzzRemoteSupervisors(f *testing.F) {
	f.Add("docker-compose", "restart", "web", `{"Service":"web","State":"running","Status":"Up 2 hours"}`, 50)
	f.Add("pm2", "start", "api-worker", `[{"name":"api-worker","pid":42,"pm2_env":{"status":"online","exec_mode":"cluster_mode"}}]`, 100)
	f.Add("systemd", "stop", "nginx.service", "nginx.service loaded active running A high performance web server", 200)
	f.Add("supervisord", "status", "workers:queue_00", "workers:queue_00 RUNNING pid 99, uptime 1:02:03", 25)
	f.Add("docker-compose", "start", "web; rm -rf /", `[{"Service":"../bad","State":"running"}]`, 10)
	f.Add("pm2", "restart", "$(whoami)", "PM2 warning\n[{\"name\":\"ok\",\"pid\":-1,\"pm2_env\":{\"status\":\"errored\"}}]", 0)

	f.Fuzz(func(t *testing.T, supervisor, action, unit, rawOutput string, lines int) {
		if cmd, err := BuildServiceCommand(supervisor, action, unit); err == nil {
			if strings.ContainsAny(cmd, "\r\n;&|`$()") {
				t.Fatalf("BuildServiceCommand produced unsafe shell metacharacters: %q", cmd)
			}
		}
		if cmd, err := BuildLogsCommand(supervisor, unit, lines); err == nil {
			if strings.ContainsAny(cmd, "\r\n;&|`$()") {
				t.Fatalf("BuildLogsCommand produced unsafe shell metacharacters: %q", cmd)
			}
		}
		if cmd, err := BuildFollowLogsCommand(supervisor, unit, lines); err == nil {
			if strings.ContainsAny(cmd, "\r\n;&|`$()") {
				t.Fatalf("BuildFollowLogsCommand produced unsafe shell metacharacters: %q", cmd)
			}
		}
		for _, svc := range ParseServicesForSupervisor(supervisor, rawOutput) {
			if _, err := ValidateServiceName(svc.Name); err != nil {
				t.Fatalf("parsed invalid service name %q for supervisor %q: %v", svc.Name, supervisor, err)
			}
		}
		for _, svc := range ParseDockerComposeServices(rawOutput) {
			if _, err := ValidateServiceName(svc.Name); err != nil {
				t.Fatalf("ParseDockerComposeServices emitted invalid name %q: %v", svc.Name, err)
			}
		}
		for _, svc := range ParsePM2Services(rawOutput) {
			if _, err := ValidateServiceName(svc.Name); err != nil {
				t.Fatalf("ParsePM2Services emitted invalid name %q: %v", svc.Name, err)
			}
		}
	})
}
