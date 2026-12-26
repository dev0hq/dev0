package redisx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	// maxLuaScriptBytes bounds script payload size sent to EVAL/EVAL_RO.
	maxLuaScriptBytes = 64 << 10
	// maxLuaArgs caps combined KEYS + ARGV count.
	maxLuaArgs = 256
	// maxPipelineCommands caps commands executed in a single pipeline batch.
	maxPipelineCommands = 100
)

// PipelineCmdResult holds the outcome of one command inside a Redis pipeline batch.
type PipelineCmdResult struct {
	Command string `json:"command"`
	OK      bool   `json:"ok"`
	Result  string `json:"result,omitempty"`
	Error   string `json:"error,omitempty"`
}

func isUnknownCommandErr(err error, cmd string) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "unknown command") && strings.Contains(low, strings.ToLower(cmd))
}

func ensureLuaContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, 10*time.Second)
}

// EvalLua executes a Redis Lua script using EVAL_RO when readOnly (or conn.ReadOnly) is true,
// rejecting execution rather than falling back to mutating EVAL if EVAL_RO is unavailable.
func EvalLua(ctx context.Context, conn store.DBConnection, pw, script string, keys, args []string, readOnly bool) (any, error) {
	return NewClient(nil).EvalLua(ctx, conn, pw, script, keys, args, readOnly)
}

// EvalLua executes a Redis Lua script using Client pooling and optional SSH tunneling.
func (c *Client) EvalLua(ctx context.Context, conn store.DBConnection, pw, script string, keys, args []string, readOnly bool) (any, error) {
	if strings.TrimSpace(script) == "" {
		return nil, fmt.Errorf("lua script is required")
	}
	if len(script) > maxLuaScriptBytes {
		return nil, fmt.Errorf("lua script exceeds maximum size (%d bytes)", maxLuaScriptBytes)
	}
	if len(keys)+len(args) > maxLuaArgs {
		return nil, fmt.Errorf("lua script exceeds maximum key+arg count (%d)", maxLuaArgs)
	}

	effectiveRO := readOnly || conn.ReadOnly
	rc, release, err := c.acquire(conn, pw)
	if err != nil {
		return nil, fmt.Errorf("%s", store.Redact(err.Error()))
	}
	defer release()

	callCtx, cancel := ensureLuaContext(ctx)
	defer cancel()

	cmdName := "EVAL"
	if effectiveRO {
		cmdName = "EVAL_RO"
	}
	doArgs := make([]any, 0, 3+len(keys)+len(args))
	doArgs = append(doArgs, cmdName, script, len(keys))
	for _, k := range keys {
		doArgs = append(doArgs, k)
	}
	for _, a := range args {
		doArgs = append(doArgs, a)
	}

	res, err := rc.Do(callCtx, doArgs...).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		if effectiveRO && isUnknownCommandErr(err, "EVAL_RO") {
			return nil, fmt.Errorf("read-only Lua requires Redis 7+ EVAL_RO support (mutating EVAL refused)")
		}
		return nil, fmt.Errorf("%s", store.Redact(err.Error()))
	}
	return res, nil
}

// RunPipeline validates and executes up to 100 Redis commands in a single pipeline round-trip.
// When readOnly (or conn.ReadOnly) is true, any mutating command rejects the entire batch before execution.
func RunPipeline(ctx context.Context, conn store.DBConnection, pw string, commands []string, readOnly bool) ([]PipelineCmdResult, error) {
	return NewClient(nil).RunPipeline(ctx, conn, pw, commands, readOnly)
}

// RunPipeline validates and executes up to 100 Redis commands using Client pooling and optional SSH tunneling.
func (c *Client) RunPipeline(ctx context.Context, conn store.DBConnection, pw string, commands []string, readOnly bool) ([]PipelineCmdResult, error) {
	cleaned := make([]string, 0, len(commands))
	for _, raw := range commands {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		cleaned = append(cleaned, line)
	}
	if len(cleaned) == 0 {
		return []PipelineCmdResult{}, nil
	}
	if len(cleaned) > maxPipelineCommands {
		return nil, fmt.Errorf("pipeline exceeds maximum of %d commands (got %d)", maxPipelineCommands, len(cleaned))
	}

	effectiveRO := readOnly || conn.ReadOnly
	tokenized := make([][]string, len(cleaned))
	for i, line := range cleaned {
		if err := ValidateCommand(line, effectiveRO, true); err != nil {
			return nil, fmt.Errorf("command %d rejected: %w", i+1, err)
		}
		parts, err := TokenizeCommand(line)
		if err != nil {
			return nil, fmt.Errorf("command %d parse error: %w", i+1, err)
		}
		tokenized[i] = parts
	}

	rc, release, err := c.acquire(conn, pw)
	if err != nil {
		return nil, fmt.Errorf("%s", store.Redact(err.Error()))
	}
	defer release()

	callCtx, cancel := ensureLuaContext(ctx)
	defer cancel()

	pipe := rc.Pipeline()
	cmds := make([]*redis.Cmd, len(tokenized))
	for i, parts := range tokenized {
		doArgs := make([]any, len(parts))
		for j, p := range parts {
			doArgs[j] = p
		}
		cmds[i] = pipe.Do(callCtx, doArgs...)
	}
	_, _ = pipe.Exec(callCtx)

	results := make([]PipelineCmdResult, len(cleaned))
	for i, line := range cleaned {
		safeLine := sanitizeRedisCommandLine(line)
		val, cmdErr := cmds[i].Result()
		if cmdErr != nil {
			if errors.Is(cmdErr, redis.Nil) {
				results[i] = PipelineCmdResult{
					Command: safeLine,
					OK:      true,
					Result:  "null",
				}
				continue
			}
			results[i] = PipelineCmdResult{
				Command: safeLine,
				OK:      false,
				Error:   store.Redact(cmdErr.Error()),
			}
			continue
		}
		results[i] = PipelineCmdResult{
			Command: safeLine,
			OK:      true,
			Result:  formatRedisJSON(val, ""),
		}
	}
	return results, nil
}
