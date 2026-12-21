package remote

import (
	"strings"
	"testing"
)

func TestDockerComposeSupervisorCommandsAndParsing(t *testing.T) {
	listCmd, err := BuildListServicesCommand(SupervisorDockerCompose)
	if err != nil {
		t.Fatalf("list cmd: %v", err)
	}
	if listCmd != "docker compose ps --all --format json" {
		t.Fatalf("unexpected compose list cmd: %q", listCmd)
	}

	cases := map[string]string{
		ActionStatus:  "docker compose ps --all --format json -- 'api'",
		ActionStart:   "docker compose up -d -- 'api'",
		ActionStop:    "docker compose stop -- 'api'",
		ActionRestart: "docker compose restart -- 'api'",
	}
	for act, want := range cases {
		got, err := BuildServiceCommand(SupervisorDockerCompose, act, "api")
		if err != nil {
			t.Fatalf("BuildServiceCommand(%s): %v", act, err)
		}
		if got != want {
			t.Fatalf("action %s: got %q want %q", act, got, want)
		}
	}

	// Shell injection must be rejected.
	for _, bad := range []string{"api; id", "$(id)", "api && whoami", "../etc", "-f"} {
		if _, err := BuildServiceCommand(SupervisorDockerCompose, ActionRestart, bad); err == nil {
			t.Fatalf("expected injection rejection for %q", bad)
		}
	}

	logCmd, err := BuildLogsCommand(SupervisorDockerCompose, "api", 50)
	if err != nil || logCmd != "docker compose logs --no-color --tail 50 -- 'api'" {
		t.Fatalf("unexpected compose logs cmd: %q err=%v", logCmd, err)
	}
	followCmd, err := BuildFollowLogsCommand(SupervisorDockerCompose, "api", 25)
	if err != nil || followCmd != "docker compose logs --no-color -f --tail 25 -- 'api'" {
		t.Fatalf("unexpected compose follow cmd: %q err=%v", followCmd, err)
	}

	// NDJSON output parsing.
	ndjson := strings.Join([]string{
		`{"Service":"web","Name":"proj-web-1","State":"running","Status":"Up 3 hours (healthy)","Health":"healthy"}`,
		`{"Service":"worker","Name":"proj-worker-1","State":"exited","Status":"Exited (1) 2 minutes ago"}`,
		`{"Service":"bad;name","State":"running"}`,
	}, "\n")
	svcs := ParseServicesForSupervisor(SupervisorDockerCompose, ndjson)
	if len(svcs) != 2 {
		t.Fatalf("expected 2 valid services, got %d (%+v)", len(svcs), svcs)
	}
	if svcs[0].Name != "web" || svcs[0].State != "running" || svcs[0].SubState != "healthy" {
		t.Fatalf("unexpected web service: %+v", svcs[0])
	}
	if svcs[1].Name != "worker" || svcs[1].State != "failed" {
		t.Fatalf("unexpected worker service: %+v", svcs[1])
	}

	// JSON array output parsing.
	arr := `[{"Service":"db","State":"exited","Status":"Exited (0) 5 minutes ago"}]`
	svcsArr := ParseDockerComposeServices(arr)
	if len(svcsArr) != 1 || svcsArr[0].Name != "db" || svcsArr[0].State != "stopped" {
		t.Fatalf("unexpected array compose parse: %+v", svcsArr)
	}
}

func TestPM2SupervisorCommandsAndParsing(t *testing.T) {
	listCmd, err := BuildListServicesCommand(SupervisorPM2)
	if err != nil || listCmd != "pm2 jlist" {
		t.Fatalf("unexpected pm2 list cmd: %q err=%v", listCmd, err)
	}
	got, err := BuildServiceCommand(SupervisorPM2, ActionRestart, "api-server")
	if err != nil || got != "pm2 restart 'api-server'" {
		t.Fatalf("unexpected pm2 restart cmd: %q err=%v", got, err)
	}
	logCmd, err := BuildLogsCommand(SupervisorPM2, "api-server", 75)
	if err != nil || logCmd != "pm2 logs 'api-server' --nostream --raw --lines 75" {
		t.Fatalf("unexpected pm2 logs cmd: %q err=%v", logCmd, err)
	}
	followCmd, err := BuildFollowLogsCommand(SupervisorPM2, "api-server", 40)
	if err != nil || followCmd != "pm2 logs 'api-server' --raw --lines 40" {
		t.Fatalf("unexpected pm2 follow cmd: %q err=%v", followCmd, err)
	}

	raw := "[PM2] Spawning PM2 daemon\n" + `[
		{"name":"api-server","pid":4210,"pm2_env":{"status":"online","exec_mode":"cluster_mode"}},
		{"name":"mailer","pid":0,"pm2_env":{"status":"errored","exec_mode":"fork_mode"}},
		{"name":"bad;unit","pid":1,"pm2_env":{"status":"online"}}
	]`
	svcs := ParseServicesForSupervisor(SupervisorPM2, raw)
	if len(svcs) != 2 {
		t.Fatalf("expected 2 valid pm2 services, got %d (%+v)", len(svcs), svcs)
	}
	if svcs[0].Name != "api-server" || svcs[0].State != "running" || svcs[0].PID != 4210 {
		t.Fatalf("unexpected pm2 service[0]: %+v", svcs[0])
	}
	if svcs[1].Name != "mailer" || svcs[1].State != "failed" {
		t.Fatalf("unexpected pm2 service[1]: %+v", svcs[1])
	}
}
