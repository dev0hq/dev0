package httpclient

import (
	"context"
	"maps"
	"strings"
	"time"
)

const maxCollectionRunSteps = 100

// CollectionStep describes one sequential request step inside a Collection Runner execution.
type CollectionStep struct {
	RequestID  string          `json:"requestId"`
	Name       string          `json:"name"`
	Request    Request         `json:"request"`
	Extractors []ExtractorRule `json:"extractors,omitempty"`
	Assertions []AssertionRule `json:"assertions,omitempty"`
}

// CollectionStepResult records the outcome of executing one CollectionStep.
type CollectionStepResult struct {
	Index           int               `json:"index"`
	RequestID       string            `json:"requestId"`
	Name            string            `json:"name"`
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Status          int               `json:"status"`
	DurationMs      int64             `json:"durationMs"`
	Passed          bool              `json:"passed"`
	Error           string            `json:"error,omitempty"`
	Assertions      []AssertionResult `json:"assertions,omitempty"`
	PublicExtracted map[string]string `json:"publicExtracted,omitempty"`
}

// CollectionRunResult aggregates all step outcomes for a sequential collection run.
type CollectionRunResult struct {
	CollectionID     string                 `json:"collectionId"`
	CollectionName   string                 `json:"collectionName"`
	EnvironmentID    string                 `json:"environmentId,omitempty"`
	TotalSteps       int                    `json:"totalSteps"`
	ExecutedSteps    int                    `json:"executedSteps"`
	PassedSteps      int                    `json:"passedSteps"`
	FailedSteps      int                    `json:"failedSteps"`
	TotalAssertions  int                    `json:"totalAssertions"`
	PassedAssertions int                    `json:"passedAssertions"`
	FailedAssertions int                    `json:"failedAssertions"`
	DurationMs       int64                  `json:"durationMs"`
	Aborted          bool                   `json:"aborted,omitempty"`
	Steps            []CollectionStepResult `json:"steps"`
}

// CollectionRunOptions configures sequential execution, environment variables, and callbacks.
type CollectionRunOptions struct {
	CollectionID   string
	CollectionName string
	EnvironmentID  string
	EnvVars        map[string]string
	SessionVars    map[string]string
	StopOnError    bool
	MaxSteps       int
	OnStepComplete func(step CollectionStepResult)
}

// StepExecutor sends one HTTP request (defaults to SendWithContext when nil).
type StepExecutor func(ctx context.Context, req Request) (Response, error)

// RunCollection executes steps sequentially, chaining extracted variables into rolling sessionVars
// while redacting any sensitive extracted values from PublicExtracted, and evaluates assertions per step.
// Returns the aggregate result and the updated rolling session variables map.
func RunCollection(
	ctx context.Context,
	steps []CollectionStep,
	opts CollectionRunOptions,
	execFn StepExecutor,
) (CollectionRunResult, map[string]string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if execFn == nil {
		execFn = SendWithContext
	}
	capSteps := opts.MaxSteps
	if capSteps <= 0 || capSteps > maxCollectionRunSteps {
		capSteps = maxCollectionRunSteps
	}
	bounded := steps
	if len(bounded) > capSteps {
		bounded = bounded[:capSteps]
	}

	rollingSession := make(map[string]string, len(opts.SessionVars))
	maps.Copy(rollingSession, opts.SessionVars)

	startAll := time.Now()
	out := CollectionRunResult{
		CollectionID:   opts.CollectionID,
		CollectionName: opts.CollectionName,
		EnvironmentID:  opts.EnvironmentID,
		TotalSteps:     len(bounded),
		Steps:          make([]CollectionStepResult, 0, len(bounded)),
	}

	for idx, step := range bounded {
		if err := ctx.Err(); err != nil {
			out.Aborted = true
			break
		}

		interp := InterpolateRequest(step.Request, opts.EnvVars, rollingSession)
		method := strings.ToUpper(strings.TrimSpace(step.Request.Method))
		if method == "" {
			method = "GET"
		}
		stepRes := CollectionStepResult{
			Index:     idx,
			RequestID: step.RequestID,
			Name:      step.Name,
			Method:    method,
			// Keep uninterpolated URL template so secret variables are never surfaced in run output.
			URL: step.Request.URL,
		}

		stepStart := time.Now()
		resp, err := execFn(ctx, interp.Request)
		stepRes.DurationMs = time.Since(stepStart).Milliseconds()
		out.ExecutedSteps++

		if err != nil {
			stepRes.Error = err.Error()
			stepRes.Passed = false
			out.FailedSteps++
			out.Steps = append(out.Steps, stepRes)
			if opts.OnStepComplete != nil {
				opts.OnStepComplete(stepRes)
			}
			if opts.StopOnError {
				out.Aborted = true
				break
			}
			continue
		}

		stepRes.Status = resp.Status
		if resp.DurationMs > 0 {
			stepRes.DurationMs = resp.DurationMs
		}

		// Extract variables into rolling sessionVars; mask secret keys in PublicExtracted.
		if len(step.Extractors) > 0 {
			rawExtracted := EvaluateExtractors(resp, step.Extractors)
			secretByName := make(map[string]bool, len(step.Extractors))
			for _, ex := range step.Extractors {
				if ex.IsSecret || IsSecretVarName(ex.TargetVar) {
					secretByName[strings.TrimSpace(ex.TargetVar)] = true
				}
			}
			if len(rawExtracted) > 0 {
				stepRes.PublicExtracted = make(map[string]string, len(rawExtracted))
				for k, v := range rawExtracted {
					rollingSession[k] = v
					if secretByName[k] || IsSecretVarName(k) {
						stepRes.PublicExtracted[k] = "[REDACTED]"
					} else {
						stepRes.PublicExtracted[k] = v
					}
				}
			}
		}

		// Evaluate assertions.
		allPassed := resp.Status >= 200 && resp.Status < 400
		if len(step.Assertions) > 0 {
			aResults := EvaluateAssertions(resp, step.Assertions)
			stepRes.Assertions = aResults
			allPassed = true
			for _, ar := range aResults {
				out.TotalAssertions++
				if ar.Passed {
					out.PassedAssertions++
				} else {
					out.FailedAssertions++
					allPassed = false
				}
			}
		}

		stepRes.Passed = allPassed
		if allPassed {
			out.PassedSteps++
		} else {
			out.FailedSteps++
		}
		out.Steps = append(out.Steps, stepRes)
		if opts.OnStepComplete != nil {
			opts.OnStepComplete(stepRes)
		}
		if !allPassed && opts.StopOnError {
			out.Aborted = true
			break
		}
	}

	out.DurationMs = time.Since(startAll).Milliseconds()
	return out, rollingSession
}
