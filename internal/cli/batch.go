package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/yaklang/reify/schema"
	"github.com/yaklang/yaklang/common/yak/binary/service"
)

// maxBatchRequests bounds one batch. A larger list is a usage error rather
// than a slow run that is hard to interrupt.
const (
	maxBatchRequests   = 1000
	maxBatchInputBytes = 16 << 20 // 16 MiB cap on batch stdin/file payload
)

type inBatchContextKey struct{}

// BatchOptions controls one batch run.
type BatchOptions struct {
	FailFast bool
	Hex      bool
	// MaxRequests overrides maxBatchRequests when positive.
	MaxRequests int
}

// batchRequest is one request. A bare ["sections", "/bin/ls"] array is also
// accepted, which keeps the JSONL form short.
type batchRequest struct {
	ID   string   `json:"id"`
	Args []string `json:"args"`
}

func (r *batchRequest) UnmarshalJSON(data []byte) error {
	var args []string
	if err := json.Unmarshal(data, &args); err == nil {
		r.Args = args
		return nil
	}
	type plain batchRequest
	var value plain
	if err := json.Unmarshal(data, &value); err != nil {
		return fmt.Errorf("request must be an args array or an object with id and args: %w", err)
	}
	*r = batchRequest(value)
	return nil
}

// ParseBatchRequests accepts a JSON array, a JSONL stream of requests, or
// {"requests": [...]}.
func ParseBatchRequests(data []byte) ([]batchRequest, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("batch input is empty")
	}
	var requests []batchRequest
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &requests); err != nil {
			return nil, fmt.Errorf("batch array: %w", err)
		}
	case '{':
		decoder := json.NewDecoder(bytes.NewReader(trimmed))
		var items []json.RawMessage
		for {
			var raw json.RawMessage
			if err := decoder.Decode(&raw); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, fmt.Errorf("batch line %d: %w", len(items)+1, err)
			}
			items = append(items, raw)
		}
		if len(items) == 1 {
			var envelope struct {
				Requests []batchRequest `json:"requests"`
				ID       string         `json:"id"`
				Args     []string       `json:"args"`
			}
			if err := json.Unmarshal(items[0], &envelope); err != nil {
				return nil, fmt.Errorf("batch object: %w", err)
			}
			switch {
			case envelope.Requests != nil:
				requests = envelope.Requests
			case envelope.Args != nil:
				requests = []batchRequest{{ID: envelope.ID, Args: envelope.Args}}
			default:
				return nil, errors.New(`batch object must contain "requests" or "args"`)
			}
			break
		}
		for index, raw := range items {
			var request batchRequest
			if err := json.Unmarshal(raw, &request); err != nil {
				return nil, fmt.Errorf("batch line %d: %w", index+1, err)
			}
			requests = append(requests, request)
		}
	default:
		decoder := json.NewDecoder(bytes.NewReader(trimmed))
		for {
			var request batchRequest
			if err := decoder.Decode(&request); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, fmt.Errorf("batch line %d: %w", len(requests)+1, err)
			}
			requests = append(requests, request)
		}
	}
	if len(requests) == 0 {
		return nil, errors.New("batch requires at least one request")
	}
	for index := range requests {
		if len(requests[index].Args) == 0 {
			return nil, fmt.Errorf("request %d has no args", index)
		}
		if requests[index].ID == "" {
			requests[index].ID = strconv.Itoa(index)
		}
	}
	return requests, nil
}

// ExecuteBatch runs every request through the same in-process CLI entry point
// a single command uses, so a batch item is byte-identical to that command.
func ExecuteBatch(ctx context.Context, requests []batchRequest, options BatchOptions) *schema.Report {
	started := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	report := schema.New("batch")
	report.Backend = schema.BackendYaklangReify
	if ctx.Value(inBatchContextKey{}) != nil {
		report.Fail(schema.CodeUsage, "nested batch is not supported")
		return report
	}
	ctx = context.WithValue(ctx, inBatchContextKey{}, true)
	ctx, releaseCache := service.WithArtifactCache(ctx)
	defer releaseCache()
	limit := options.MaxRequests
	if limit <= 0 || limit > maxBatchRequests {
		limit = maxBatchRequests
	}
	if len(requests) > limit {
		report.Fail(schema.CodeUsage, fmt.Sprintf("batch has %d requests; the limit is %d", len(requests), limit))
		return report
	}
	failed := false
	for _, request := range requests {
		if err := ctx.Err(); err != nil {
			item := schema.BatchItem{
				ID:       request.ID,
				Command:  commandName(request.Args),
				Error:    err.Error(),
				ExitCode: ExitTimeout,
			}
			report.Results = append(report.Results, item)
			report.Stats.BatchFailed++
			failed = true
			report.Stats.Limit = len(requests)
			report.Stats.ElapsedMS = time.Since(started).Milliseconds()
			report.Fail(schema.CodeTimeout, "batch canceled: "+err.Error())
			return report
		}
		item := schema.BatchItem{ID: request.ID, Command: commandName(request.Args)}
		if failed && options.FailFast {
			item.Skipped = true
			item.Error = "skipped after an earlier failure"
			report.Results = append(report.Results, item)
			report.Stats.BatchSkipped++
			continue
		}
		if item.Command == "batch" {
			item.Error = "nested batch is not supported"
			item.ExitCode = ExitUsage
			report.Results = append(report.Results, item)
			report.Stats.BatchFailed++
			failed = true
			continue
		}
		args := append([]string(nil), request.Args...)
		if options.Hex {
			args = appendMissingFlag(args, "--hex")
		}
		args = appendMissingFlag(args, "--json")
		var stdout, stderr bytes.Buffer
		code := Run(ctx, args, Env{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr})
		item.ExitCode = code
		item.OK = code == ExitOK
		if decoded, err := decodeReport(stdout.Bytes()); err == nil {
			item.Report = decoded
		} else if message := strings.TrimSpace(stderr.String()); message != "" {
			item.Error = message
		} else {
			item.Error = err.Error()
		}
		if !item.OK {
			report.Stats.BatchFailed++
			failed = true
		} else {
			report.Stats.BatchOK++
		}
		report.Results = append(report.Results, item)
	}
	report.Stats.Limit = len(requests)
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	if failed {
		report.Fail(schema.CodeBackendFailed, "one or more batch requests failed")
	}
	return report
}

func decodeReport(data []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode report: %w", err)
	}
	if value == nil {
		return nil, errors.New("decode report: not a JSON object")
	}
	return value, nil
}

// appendMissingFlag keeps a caller-provided flag authoritative.
func appendMissingFlag(args []string, flag string) []string {
	for _, arg := range args {
		if arg == flag || strings.HasPrefix(arg, flag+"=") {
			return args
		}
	}
	return append(args, flag)
}

func commandName(args []string) string {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--json" || arg == "--hex" || strings.HasPrefix(arg, "--hex="):
		case arg == "--no-cache" || arg == "--refresh" || arg == "--cache-status":
		case strings.HasPrefix(arg, "--store="):
		case arg == "--store" && index+1 < len(args):
			index++
		case strings.HasPrefix(arg, "--timeout="):
		case arg == "--timeout" && index+1 < len(args):
			index++
		default:
			return arg
		}
	}
	return ""
}

func runBatch(ctx context.Context, args []string, env Env) int {
	f := newFlags("batch", env.Stderr)
	failFast := f.set.Bool("fail-fast", false, "stop after the first failing request")
	f.File()
	maxRequests := f.set.Int("max-requests", maxBatchRequests, "reject a batch with more requests than this")
	jsonOut := f.JSON()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("batch", env, *jsonOut, err)
	}
	if ctx != nil && ctx.Value(inBatchContextKey{}) != nil {
		return usageFail("batch", env, *jsonOut, errors.New("nested batch is not supported"))
	}
	path := ""
	if len(positionals) > 0 || (f.file != nil && strings.TrimSpace(*f.file) != "") {
		path, err = f.Input(positionals)
		if err != nil {
			return usageFail("batch", env, *jsonOut, fmt.Errorf("%v\nusage: reify batch [--file PATH] [--fail-fast]", err))
		}
	}
	var data []byte
	if path == "" || path == "-" {
		data, err = io.ReadAll(io.LimitReader(env.Stdin, maxBatchInputBytes+1))
		if err == nil && len(data) > maxBatchInputBytes {
			return usageFail("batch", env, *jsonOut, fmt.Errorf("batch input exceeds %d-byte safety limit", maxBatchInputBytes))
		}
	} else {
		info, statErr := os.Stat(path)
		if statErr != nil {
			return usageFail("batch", env, *jsonOut, fmt.Errorf("read batch requests: %w", statErr))
		}
		if info.Size() > maxBatchInputBytes {
			return usageFail("batch", env, *jsonOut, fmt.Errorf("batch file %s (%d bytes) exceeds %d-byte safety limit", path, info.Size(), maxBatchInputBytes))
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return usageFail("batch", env, *jsonOut, fmt.Errorf("read batch requests: %w", err))
	}
	requests, err := ParseBatchRequests(data)
	if err != nil {
		return usageFail("batch", env, *jsonOut, err)
	}
	report := ExecuteBatch(ctx, requests, BatchOptions{FailFast: *failFast, Hex: *f.hex, MaxRequests: *maxRequests})
	return emit(report, *jsonOut, f, env, func() { renderBatch(report, env.Stdout) })
}
