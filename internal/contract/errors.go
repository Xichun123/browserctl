package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	SchemaVersion = "browserctl/1"
)

// CLIVersion is overridden at release build time via -ldflags -X.
var CLIVersion = "0.2.1"

// Exit codes cleanly separated from business status.
const (
	ExitOK         = 0
	ExitFailure    = 1
	ExitUsage      = 2
	ExitBridge     = 3
	ExitNeedsHuman = 4
	ExitTimeout    = 5
)

// NextAction describes a structured recommended next CLI invocation.
type NextAction struct {
	Op   string         `json:"op"`
	Args map[string]any `json:"args,omitempty"`
}

// Failure is a structured domain/CLI error with machine-readable recovery guidance.
type Failure struct {
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Field      string         `json:"field,omitempty"`
	Constraint string         `json:"constraint,omitempty"`
	Hint       string         `json:"hint,omitempty"`
	Next       *NextAction    `json:"next,omitempty"`
	Details    map[string]any `json:"-"`
}

func (f *Failure) Error() string {
	return f.Code + ": " + f.Message
}

func NewFailure(code, message, hint string, details ...map[string]any) *Failure {
	d := map[string]any{}
	if len(details) > 0 && details[0] != nil {
		for k, v := range details[0] {
			d[k] = v
		}
	}
	return &Failure{Code: code, Message: message, Hint: hint, Details: d}
}

func Usage(message, cmd string) *Failure {
	f := &Failure{
		Code:    "USAGE",
		Message: message,
		Hint:    "browserctl help",
		Details: map[string]any{},
	}
	if cmd != "" {
		f.Hint = "browserctl schema " + cmd
		f.Next = &NextAction{Op: "schema", Args: map[string]any{"command": cmd}}
	} else {
		f.Next = &NextAction{Op: "help"}
	}
	return f
}

func UsageField(cmd, field, constraint, message string, extra map[string]any) *Failure {
	f := Usage(message, cmd)
	f.Field = field
	f.Constraint = constraint
	for k, v := range extra {
		f.Details[k] = v
	}
	return f
}

func AsFailure(err error) *Failure {
	if err == nil {
		return nil
	}
	var f *Failure
	if errors.As(err, &f) {
		if f.Details == nil {
			f.Details = map[string]any{}
		}
		return f
	}
	return &Failure{Code: "INTERNAL", Message: err.Error(), Details: map[string]any{}}
}

func ExitCodeFor(code string) int {
	switch code {
	case "USAGE":
		return ExitUsage
	case "BRIDGE_UNAVAILABLE":
		return ExitBridge
	case "NEEDS_HUMAN":
		return ExitNeedsHuman
	case "TIMEOUT":
		return ExitTimeout
	default:
		return ExitFailure
	}
}

// MarshalError produces the flattened JSON object for error responses,
// keeping control fields (code, message, field, constraint, hint, next) first.
func (f *Failure) ToMap() map[string]any {
	// We serialize through OrderedError for deterministic key ordering!
	m := map[string]any{
		"code":    f.Code,
		"message": f.Message,
	}
	if f.Field != "" {
		m["field"] = f.Field
	}
	if f.Constraint != "" {
		m["constraint"] = f.Constraint
	}
	if f.Hint != "" {
		m["hint"] = f.Hint
	}
	if f.Next != nil {
		m["next"] = f.Next
	}
	for k, v := range f.Details {
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return m
}

// ErrorPayload marshals control fields first, then extra detail fields.
type ErrorPayload struct {
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Field      string         `json:"field,omitempty"`
	Constraint string         `json:"constraint,omitempty"`
	Hint       string         `json:"hint,omitempty"`
	Next       *NextAction    `json:"next,omitempty"`
	Dispatched *bool          `json:"dispatched,omitempty"`
	Outcome    string         `json:"outcome,omitempty"`
	Details    map[string]any `json:"-"`
}

func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

func (e *ErrorPayload) MarshalJSON() ([]byte, error) {
	type Alias ErrorPayload
	base, err := marshalNoEscape((*Alias)(e))
	if err != nil {
		return nil, err
	}
	if len(e.Details) == 0 {
		return base, nil
	}
	extra := map[string]any{}
	for k, v := range e.Details {
		switch k {
		case "code", "message", "field", "constraint", "hint", "next", "dispatched", "outcome":
			continue
		default:
			extra[k] = v
		}
	}
	if len(extra) == 0 {
		return base, nil
	}
	eb, err := marshalNoEscape(extra)
	if err != nil {
		return nil, err
	}
	// Merge two JSON objects while preserving base fields first.
	if len(base) < 2 || len(eb) < 2 || string(eb) == "{}" {
		return base, nil
	}
	out := make([]byte, 0, len(base)+len(eb))
	out = append(out, base[:len(base)-1]...)
	out = append(out, ',')
	out = append(out, eb[1:]...)
	return out, nil
}

func FailureToPayload(f *Failure) *ErrorPayload {
	ep := &ErrorPayload{
		Code:       f.Code,
		Message:    f.Message,
		Field:      f.Field,
		Constraint: f.Constraint,
		Hint:       f.Hint,
		Next:       f.Next,
		Details:    map[string]any{},
	}
	for k, v := range f.Details {
		if k == "dispatched" {
			if b, ok := v.(bool); ok {
				ep.Dispatched = &b
				continue
			}
		}
		if k == "outcome" {
			if s, ok := v.(string); ok {
				ep.Outcome = s
				continue
			}
		}
		ep.Details[k] = v
	}
	return ep
}

// Envelope is the single top-level JSON response contract.
// Control fields ALWAYS precede potentially large `data` payloads.
type Envelope struct {
	Schema     string        `json:"schema"`
	OK         bool          `json:"ok"`
	Status     string        `json:"status"`
	Command    string        `json:"command,omitempty"`
	ExitCode   int           `json:"exit_code"`
	Context    string        `json:"context,omitempty"`
	Session    string        `json:"session,omitempty"`
	Browser    string        `json:"browser,omitempty"`
	Profile    string        `json:"profile,omitempty"`
	Tab        string        `json:"tab,omitempty"`
	Truncated  bool          `json:"truncated,omitempty"`
	HasMore    bool          `json:"has_more,omitempty"`
	Next       *NextAction   `json:"next,omitempty"`
	SpillFile  string        `json:"spill_file,omitempty"`
	SpillShape string        `json:"spill_shape,omitempty"`
	Error      *ErrorPayload `json:"error,omitempty"`
	Data       any           `json:"data,omitempty"`
}

func SuccessEnvelope(cmd string, data any) *Envelope {
	env := &Envelope{
		Schema:   SchemaVersion,
		OK:       true,
		Status:   "ok",
		Command:  cmd,
		ExitCode: ExitOK,
		Data:     data,
	}
	if m, ok := data.(map[string]any); ok {
		if out, ok := m["outcome"].(string); ok {
			switch out {
			case "preview":
				env.Status = "preview"
			case "unchanged":
				env.Status = "unchanged"
			}
		}
		if prev, ok := m["preview"].(bool); ok && prev {
			env.Status = "preview"
		}
		if hm, ok := m["has_more"].(bool); ok && hm {
			env.HasMore = true
		} else if nxt, exists := m["next"]; exists && nxt != nil {
			env.HasMore = true
		}
	}
	return env
}

func ErrorEnvelope(cmd string, err error) *Envelope {
	f := AsFailure(err)
	code := ExitCodeFor(f.Code)
	status := "error"
	if f.Code == "NEEDS_HUMAN" {
		status = "needs_human"
	} else if out, ok := f.Details["outcome"].(string); ok && out == "unknown" {
		status = "unknown"
	}
	env := &Envelope{
		Schema:   SchemaVersion,
		OK:       false,
		Status:   status,
		Command:  cmd,
		ExitCode: code,
		Error:    FailureToPayload(f),
	}
	if s, ok := f.Details["session"].(string); ok && s != "" {
		env.Session = s
	}
	if b, ok := f.Details["browser"].(string); ok && b != "" {
		env.Browser = b
	}
	if p, ok := f.Details["profile"].(string); ok && p != "" {
		env.Profile = p
	}
	if t, ok := f.Details["tab"].(string); ok && t != "" {
		env.Tab = t
	}
	return env
}

func FormatInt(v int) string {
	return fmt.Sprintf("%d", v)
}
