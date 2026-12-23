package codemode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
)

type processPipes struct {
	requests, responses, terminal                *os.File
	childRequests, childResponses, childTerminal *os.File
}

func openPipes() (*processPipes, error) {
	p := &processPipes{}
	var err error
	p.requests, p.childRequests, err = os.Pipe()
	if err == nil {
		p.childResponses, p.responses, err = os.Pipe()
	}
	if err == nil {
		p.terminal, p.childTerminal, err = os.Pipe()
	}
	if err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func closeFiles(files ...*os.File) {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
}
func (p *processPipes) closeChildEnds() {
	closeFiles(p.childRequests, p.childResponses, p.childTerminal)
}
func (p *processPipes) closeHostEnds() { closeFiles(p.requests, p.responses, p.terminal) }
func (p *processPipes) close()         { p.closeChildEnds(); p.closeHostEnds() }

type terminalResult struct {
	Status         string          `json:"status"`
	Result         json.RawMessage `json:"result,omitempty"`
	ErrorCode      string          `json:"errorCode,omitempty"`
	RuntimeVersion string          `json:"runtimeVersion,omitempty"`
	CompiledCode   string          `json:"compiledCode,omitempty"`
}

func readTerminal(reader io.Reader, budget Budget) (terminalResult, error) {
	limit := 6*budget.MaxSourceBytes + 6*budget.MaxResultBytes + 4096
	raw, err := io.ReadAll(io.LimitReader(reader, int64(limit+1)))
	if err != nil {
		return terminalResult{}, err
	}
	var result terminalResult
	if len(raw) > limit || json.Unmarshal(raw, &result) != nil ||
		(result.Status != "completed" && result.Status != "failed") {
		return result, errors.New("invalid diagnostic terminal")
	}
	return result, nil
}

type bridgeResult struct {
	calls []Call
	code  string
}
type response struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *queryError     `json:"error,omitempty"`
}
type queryError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func serveQueries(ctx context.Context, reader io.Reader, writer io.Writer, tools Tools, budget Budget) bridgeResult {
	result := bridgeResult{}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), budget.MaxInputBytes+4096)
	inputBytes, outputBytes, lastID := 0, 0, 0
	for scanner.Scan() {
		call, err := decodeCall(scanner.Bytes(), lastID)
		if err != nil {
			result.code = "protocol_failed"
			return result
		}
		lastID = call.ID
		inputBytes += len(call.Arguments)
		code := queryLimit(ctx, call, tools, budget, len(result.calls), inputBytes)
		if code == "" {
			call.Result, code = tracedQuery(ctx, call, tools[call.Method])
		}
		if outputBytes+len(call.Result) > budget.MaxOutputBytes {
			call.Result, code = nil, "output_limit"
		}
		outputBytes += len(call.Result)
		call.ErrorCode = code
		result.calls = append(result.calls, call)
		wire := response{ID: call.ID, Result: call.Result}
		if code != "" {
			wire.Error = &queryError{Code: code, Message: "Diagnostic query could not complete"}
		}
		if err := json.NewEncoder(writer).Encode(wire); err != nil {
			result.code = "protocol_failed"
			return result
		}
		if code != "" {
			result.code = code
			return result
		}
	}
	if scanner.Err() != nil {
		result.code = "protocol_failed"
	}
	return result
}

func decodeCall(raw []byte, previousID int) (Call, error) {
	var call Call
	if json.Unmarshal(raw, &call) != nil || call.ID <= previousID || len(call.Arguments) == 0 ||
		call.Result != nil || call.ErrorCode != "" {
		return Call{}, errors.New("invalid diagnostic query request")
	}
	return call, nil
}

func queryLimit(ctx context.Context, call Call, tools Tools, budget Budget, count, inputBytes int) string {
	if ctx.Err() != nil {
		return "canceled"
	}
	if tools[call.Method] == nil {
		return "protocol_failed"
	}
	if count >= budget.MaxCalls {
		return "query_limit"
	}
	if inputBytes > budget.MaxInputBytes {
		return "input_limit"
	}
	return ""
}

func executeQuery(ctx context.Context, query Query, arguments json.RawMessage) (json.RawMessage, string) {
	value, err := query(ctx, arguments)
	if err != nil {
		return nil, "query_failed"
	}
	if ctx.Err() != nil {
		return nil, "canceled"
	}
	if !json.Valid(value) {
		return nil, "protocol_failed"
	}
	return value, ""
}

func publicError(code string) string {
	switch code {
	case "compile_failed", "execution_failed", "query_limit", "input_limit", "output_limit", "protocol_failed", "query_failed":
		return code
	default:
		return "execution_failed"
	}
}
