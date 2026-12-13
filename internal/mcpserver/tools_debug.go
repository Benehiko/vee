package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Benehiko/vee/internal/debugtrace"
)

type vmDebugTraceIn struct {
	Name            string `json:"name" jsonschema:"name of the VM"`
	DurationSeconds int    `json:"duration_seconds,omitempty" jsonschema:"how long to record (default 30, at most 600)"`
	Match           string `json:"match,omitempty" jsonschema:"follow the window or process whose name contains this, instead of the one that draws most frames"`
}

type vmDebugTraceOut struct {
	Program string            `json:"program"`
	Report  debugtrace.Report `json:"report"`
	Path    string            `json:"path" jsonschema:"host file with the full recording; vee debug report prints it"`
}

func (s *server) vmDebugTrace(ctx context.Context, _ *mcp.CallToolRequest, in vmDebugTraceIn) (*mcp.CallToolResult, vmDebugTraceOut, error) {
	if in.DurationSeconds == 0 {
		in.DurationSeconds = 30
	}
	rec, path, err := debugtrace.Trace(ctx, s.mgr, in.Name, debugtrace.Options{
		Duration: time.Duration(in.DurationSeconds) * time.Second,
		Match:    in.Match,
	})
	if err != nil {
		return nil, vmDebugTraceOut{}, err
	}
	return nil, vmDebugTraceOut{Program: rec.Hello.Target.Name, Report: debugtrace.Analyze(rec), Path: path}, nil
}

type vmDebugCrashesIn struct {
	Name       string `json:"name" jsonschema:"name of the VM"`
	SinceHours int    `json:"since_hours,omitempty" jsonschema:"how far back to look (default 24)"`
}

func (s *server) vmDebugCrashes(ctx context.Context, _ *mcp.CallToolRequest, in vmDebugCrashesIn) (*mcp.CallToolResult, debugtrace.CrashReport, error) {
	if in.SinceHours <= 0 {
		in.SinceHours = 24
	}
	r, err := debugtrace.Crashes(ctx, s.mgr, in.Name, time.Duration(in.SinceHours)*time.Hour)
	if err != nil {
		return nil, debugtrace.CrashReport{}, err
	}
	return nil, *r, nil
}
