package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/httpclient"
)

// RunHTTPCollection executes all saved requests in collectionID sequentially against envID
// (or the active environment when envID is empty), hydrating keyring secrets, chaining
// extracted session variables between steps, and evaluating per-request assertions.
func (api *HTTPAPI) RunHTTPCollection(collectionID, envID string, stopOnError bool) (httpclient.CollectionRunResult, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return httpclient.CollectionRunResult{}, err
	}
	colID, colName, err := api.m.resolveCollection(deps, collectionID)
	if err != nil {
		return httpclient.CollectionRunResult{}, err
	}
	savedReqs, err := api.ListHTTPRequests(colID)
	if err != nil {
		return httpclient.CollectionRunResult{}, err
	}
	if len(savedReqs) == 0 {
		return httpclient.CollectionRunResult{}, fmt.Errorf("collection %q has no saved requests", colName)
	}

	effectiveEnvID := strings.TrimSpace(envID)
	if effectiveEnvID == "" {
		effectiveEnvID = api.GetActiveHTTPEnvironment()
	} else {
		resolvedEnv, rerr := api.m.resolveEnvironmentID(deps, effectiveEnvID)
		if rerr != nil {
			return httpclient.CollectionRunResult{}, rerr
		}
		effectiveEnvID = resolvedEnv
	}

	envVars := api.m.loadEnvironmentVars(deps, effectiveEnvID)
	sessVars := api.m.snapshotSessionVars()

	steps := make([]httpclient.CollectionStep, 0, len(savedReqs))
	for _, sr := range savedReqs {
		hydrated := hydrateHTTPRequestSecrets(deps, sr.Request)
		extractors, _ := api.ListHTTPExtractors(sr.ID)
		assertions, _ := api.ListHTTPAssertions(sr.ID)
		steps = append(steps, httpclient.CollectionStep{
			RequestID:  sr.ID,
			Name:       sr.Name,
			Request:    hydrated,
			Extractors: extractors,
			Assertions: assertions,
		})
	}

	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	res, nextSession := httpclient.RunCollection(parentCtx, steps, httpclient.CollectionRunOptions{
		CollectionID:   colID,
		CollectionName: colName,
		EnvironmentID:  effectiveEnvID,
		EnvVars:        envVars,
		SessionVars:    sessVars,
		StopOnError:    stopOnError,
		OnStepComplete: func(step httpclient.CollectionStepResult) {
			Publish(deps.Bus, "http:collection-progress", step)
			if deps.EventsEmit != nil {
				deps.EventsEmit("http:collection-progress", step)
			}
		},
	}, nil)

	api.m.mu.Lock()
	if api.m.sessionVars == nil {
		api.m.sessionVars = make(map[string]string)
	}
	for k, v := range nextSession {
		api.m.sessionVars[k] = v
	}
	api.m.mu.Unlock()

	if deps.Log != nil {
		level := "ok"
		if res.FailedSteps > 0 {
			level = "warn"
		}
		deps.Log("http", level, fmt.Sprintf("collection %q: %d/%d steps passed (%d ms)", colName, res.PassedSteps, res.ExecutedSteps, res.DurationMs))
	}
	return res, nil
}

func (m *HTTPModule) resolveCollection(deps Deps, idOrName string) (string, string, error) {
	target := strings.TrimSpace(idOrName)
	if target == "" {
		return "", "", fmt.Errorf("collection ID or name is required")
	}
	cols, err := m.api.ListHTTPCollections()
	if err != nil {
		return "", "", err
	}
	for _, c := range cols {
		if c.ID == target {
			return c.ID, c.Name, nil
		}
	}
	for _, c := range cols {
		if strings.EqualFold(strings.TrimSpace(c.Name), target) {
			return c.ID, c.Name, nil
		}
	}
	return "", "", fmt.Errorf("HTTP collection %q not found", target)
}

func (m *HTTPModule) resolveEnvironmentID(deps Deps, idOrName string) (string, error) {
	target := strings.TrimSpace(idOrName)
	if target == "" {
		return "", nil
	}
	envs, err := m.api.ListHTTPEnvironments()
	if err != nil {
		return "", err
	}
	for _, e := range envs {
		if e.ID == target {
			return e.ID, nil
		}
	}
	for _, e := range envs {
		if strings.EqualFold(strings.TrimSpace(e.Name), target) {
			return e.ID, nil
		}
	}
	return "", fmt.Errorf("HTTP environment %q not found", target)
}

func (m *HTTPModule) runHTTPCLI(args []string) (any, error) {
	if len(args) == 0 || strings.EqualFold(strings.TrimSpace(args[0]), "status") {
		return m.api.WebhookStatus(), nil
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	switch sub {
	case "run":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: dev0 --cli http run <collection> [--env <env>] [--stop-on-error]")
		}
		colArg := strings.TrimSpace(args[1])
		envArg := ""
		stopOnErr := false
		for i := 2; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			switch {
			case a == "--env" && i+1 < len(args):
				envArg = strings.TrimSpace(args[i+1])
				i++
			case strings.HasPrefix(a, "--env="):
				envArg = strings.TrimSpace(strings.TrimPrefix(a, "--env="))
			case a == "--stop-on-error":
				stopOnErr = true
			}
		}
		return m.api.RunHTTPCollection(colArg, envArg, stopOnErr)
	default:
		return nil, fmt.Errorf("unknown http subcommand %q (use status or run <collection> [--env <env>])", args[0])
	}
}
