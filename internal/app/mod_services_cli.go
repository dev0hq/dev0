package app

import (
	"fmt"
	"strconv"
	"strings"
)

func (m *ServicesModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "services",
			Summary: "Manage local services: services [list|start|stop|restart|start-all|stop-all|pools|jobs] [args...]",
			Run: func(args []string) (any, error) {
				action := "list"
				if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
					action = strings.ToLower(strings.TrimSpace(args[0]))
				}
				switch action {
				case "list":
					return m.ListStatuses(), nil
				case "start":
					if len(args) < 2 {
						return nil, fmt.Errorf("usage: services start <id>")
					}
					return m.api.StartService(args[1])
				case "stop":
					if len(args) < 2 {
						return nil, fmt.Errorf("usage: services stop <id>")
					}
					if err := m.api.StopService(args[1]); err != nil {
						return nil, err
					}
					return map[string]any{"ok": true, "id": args[1]}, nil
				case "restart":
					if len(args) < 2 {
						return nil, fmt.Errorf("usage: services restart <id>")
					}
					return m.api.RestartService(args[1])
				case "start-all":
					return m.api.StartAllServices(), nil
				case "stop-all":
					return m.api.StopAllServices(), nil
				case "pools":
					return m.runPoolsCLI(args[1:])
				case "jobs":
					return m.runJobsCLI(args[1:])
				default:
					return nil, fmt.Errorf("unknown services action %q", action)
				}
			},
		},
	}
}

func (m *ServicesModule) runPoolsCLI(args []string) (any, error) {
	sub := "list"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list":
		return m.api.ListPHPPools(), nil
	case "sync":
		return m.api.SyncSitePHPPools()
	case "start":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: services pools start <version> [workers]")
		}
		if len(args) >= 3 && strings.TrimSpace(args[2]) != "" {
			w, err := strconv.Atoi(strings.TrimSpace(args[2]))
			if err != nil {
				return nil, fmt.Errorf("invalid workers count %q: %w", args[2], err)
			}
			return m.api.StartPHPPoolWithWorkers(args[1], w)
		}
		return m.api.StartPHPPool(args[1])
	case "stop":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: services pools stop <version>")
		}
		if err := m.api.StopPHPPool(args[1]); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "version": args[1]}, nil
	default:
		return nil, fmt.Errorf("unknown pools action %q (expected list|sync|start|stop)", sub)
	}
}

func (m *ServicesModule) runJobsCLI(args []string) (any, error) {
	sub := "list"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list":
		return m.api.ListScheduledJobs(), nil
	case "run":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: services jobs run <id>")
		}
		return m.api.RunScheduledJobNow(args[1])
	case "runs":
		jobID := ""
		if len(args) >= 2 {
			jobID = strings.TrimSpace(args[1])
		}
		return m.api.ListScheduledJobRuns(jobID, 30), nil
	default:
		return nil, fmt.Errorf("unknown jobs action %q (expected list|run|runs)", sub)
	}
}
