package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

// HTTPRunStepDiff compares one collection runner step across two persisted executions.
type HTTPRunStepDiff struct {
	Key             string `json:"key"`
	Name            string `json:"name"`
	Method          string `json:"method"`
	LeftStatus      int    `json:"leftStatus"`
	RightStatus     int    `json:"rightStatus"`
	LeftDurationMs  int64  `json:"leftDurationMs"`
	RightDurationMs int64  `json:"rightDurationMs"`
	DurationDeltaMs int64  `json:"durationDeltaMs"`
	LeftPassed      bool   `json:"leftPassed"`
	RightPassed     bool   `json:"rightPassed"`
	Change          string `json:"change"` // unchanged | regressed | fixed | changed | added | removed
}

// HTTPRunDiffResult summarizes step-by-step differences between two persisted collection runs.
type HTTPRunDiffResult struct {
	LeftID          string            `json:"leftId"`
	RightID         string            `json:"rightId"`
	CollectionName  string            `json:"collectionName"`
	DurationDeltaMs int64             `json:"durationDeltaMs"`
	PassedDelta     int               `json:"passedDelta"`
	FailedDelta     int               `json:"failedDelta"`
	Steps           []HTTPRunStepDiff `json:"steps"`
}

func redactRunSteps(steps []httpclient.CollectionStepResult) []httpclient.CollectionStepResult {
	out := make([]httpclient.CollectionStepResult, 0, len(steps))
	for _, s := range steps {
		cp := s
		cp.URL = store.Redact(s.URL)
		cp.Error = store.Redact(s.Error)
		if len(s.PublicExtracted) > 0 {
			cp.PublicExtracted = make(map[string]string, len(s.PublicExtracted))
			for k, v := range s.PublicExtracted {
				if isSensitiveHTTPKey(k) {
					cp.PublicExtracted[k] = "[REDACTED]"
				} else {
					cp.PublicExtracted[k] = store.Redact(v)
				}
			}
		}
		if len(s.Assertions) > 0 {
			cp.Assertions = make([]httpclient.AssertionResult, len(s.Assertions))
			for i, a := range s.Assertions {
				a.Actual = store.Redact(a.Actual)
				a.Message = store.Redact(a.Message)
				cp.Assertions[i] = a
			}
		}
		out = append(out, cp)
	}
	return out
}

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

	cookieScope := defaultHTTPCookieScope(effectiveEnvID)
	execFn := func(ctx context.Context, req httpclient.Request) (httpclient.Response, error) {
		return api.executeHTTPRequestWithJar(ctx, "", effectiveEnvID, cookieScope, req, nil, false, false)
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
	}, execFn)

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
	if deps.DB != nil && deps.DB.SQL() != nil {
		if rawSteps, merr := json.Marshal(redactRunSteps(res.Steps)); merr == nil {
			_, _ = deps.DB.SaveHTTPRun(store.HTTPRunRecord{
				CollectionID:     res.CollectionID,
				CollectionName:   res.CollectionName,
				EnvironmentID:    res.EnvironmentID,
				TotalSteps:       res.TotalSteps,
				ExecutedSteps:    res.ExecutedSteps,
				PassedSteps:      res.PassedSteps,
				FailedSteps:      res.FailedSteps,
				TotalAssertions:  res.TotalAssertions,
				PassedAssertions: res.PassedAssertions,
				FailedAssertions: res.FailedAssertions,
				DurationMs:       res.DurationMs,
				Aborted:          res.Aborted,
				ExecutedAt:       time.Now().UTC().Format(time.RFC3339Nano),
				StepsJSON:        string(rawSteps),
			})
		}
	}
	return res, nil
}

// ListHTTPRunHistory returns redacted collection runner history records (newest first).
func (api *HTTPAPI) ListHTTPRunHistory(collectionID string, limit int) ([]store.HTTPRunRecord, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListHTTPRuns(collectionID, limit)
}

// GetHTTPRun returns a single persisted collection runner execution by ID.
func (api *HTTPAPI) GetHTTPRun(runID string) (store.HTTPRunRecord, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return store.HTTPRunRecord{}, err
	}
	return deps.DB.GetHTTPRun(runID)
}

// ClearHTTPRunHistory removes persisted runner history for collectionID (or all collections when empty).
func (api *HTTPAPI) ClearHTTPRunHistory(collectionID string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	return deps.DB.ClearHTTPRuns(collectionID)
}

// DiffHTTPRuns compares two persisted collection runner executions step by step.
func (api *HTTPAPI) DiffHTTPRuns(leftID, rightID string) (HTTPRunDiffResult, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return HTTPRunDiffResult{}, err
	}
	leftRec, err := deps.DB.GetHTTPRun(leftID)
	if err != nil {
		return HTTPRunDiffResult{}, err
	}
	rightRec, err := deps.DB.GetHTTPRun(rightID)
	if err != nil {
		return HTTPRunDiffResult{}, err
	}
	var leftSteps, rightSteps []httpclient.CollectionStepResult
	_ = json.Unmarshal([]byte(leftRec.StepsJSON), &leftSteps)
	_ = json.Unmarshal([]byte(rightRec.StepsJSON), &rightSteps)

	stepKey := func(s httpclient.CollectionStepResult) string {
		if strings.TrimSpace(s.RequestID) != "" {
			return s.RequestID
		}
		return fmt.Sprintf("#%d:%s", s.Index, s.Name)
	}
	leftByKey := make(map[string]httpclient.CollectionStepResult, len(leftSteps))
	order := make([]string, 0, len(leftSteps)+len(rightSteps))
	seen := make(map[string]bool)
	for _, s := range leftSteps {
		k := stepKey(s)
		leftByKey[k] = s
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	rightByKey := make(map[string]httpclient.CollectionStepResult, len(rightSteps))
	for _, s := range rightSteps {
		k := stepKey(s)
		rightByKey[k] = s
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}

	diffs := make([]HTTPRunStepDiff, 0, len(order))
	for _, k := range order {
		ls, hasL := leftByKey[k]
		rs, hasR := rightByKey[k]
		d := HTTPRunStepDiff{Key: k}
		switch {
		case hasL && hasR:
			d.Name = rs.Name
			d.Method = rs.Method
			d.LeftStatus = ls.Status
			d.RightStatus = rs.Status
			d.LeftDurationMs = ls.DurationMs
			d.RightDurationMs = rs.DurationMs
			d.DurationDeltaMs = rs.DurationMs - ls.DurationMs
			d.LeftPassed = ls.Passed
			d.RightPassed = rs.Passed
			switch {
			case ls.Passed && !rs.Passed:
				d.Change = "regressed"
			case !ls.Passed && rs.Passed:
				d.Change = "fixed"
			case ls.Status != rs.Status:
				d.Change = "changed"
			default:
				d.Change = "unchanged"
			}
		case hasL:
			d.Name = ls.Name
			d.Method = ls.Method
			d.LeftStatus = ls.Status
			d.LeftDurationMs = ls.DurationMs
			d.LeftPassed = ls.Passed
			d.Change = "removed"
		default:
			d.Name = rs.Name
			d.Method = rs.Method
			d.RightStatus = rs.Status
			d.RightDurationMs = rs.DurationMs
			d.RightPassed = rs.Passed
			d.Change = "added"
		}
		diffs = append(diffs, d)
	}
	colName := rightRec.CollectionName
	if colName == "" {
		colName = leftRec.CollectionName
	}
	return HTTPRunDiffResult{
		LeftID:          leftRec.ID,
		RightID:         rightRec.ID,
		CollectionName:  colName,
		DurationDeltaMs: rightRec.DurationMs - leftRec.DurationMs,
		PassedDelta:     rightRec.PassedSteps - leftRec.PassedSteps,
		FailedDelta:     rightRec.FailedSteps - leftRec.FailedSteps,
		Steps:           diffs,
	}, nil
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
